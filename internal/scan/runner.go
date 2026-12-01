package scan

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	ms "github.com/Masterminds/semver/v3"
	"github.com/jackc/pgx/v5"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/auditor"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/job"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/worker"
)

// RunStats records measured transaction time for the benchmark harness.
type RunStats struct {
	CommitNanoseconds atomic.Int64
	CommitCount       atomic.Int64
}
type RunOptions struct {
	MaxDuration     time.Duration
	Stats           *RunStats
	Workers         int
	PollInterval    time.Duration
	ShutdownTimeout time.Duration
	Backoff         func(int) time.Duration
	LeaseDuration   time.Duration
}

// Run uses renewable ownership tokens. Expired work can be claimed by another
// process, and every graph commit is fenced against a stale or expired owner.
// Cancellation stops claims and drains active work within ShutdownTimeout.
func (r *Repository) Run(ctx context.Context, id string, registry auditor.RegistryClient, opts RunOptions) error {
	if opts.Workers <= 0 {
		opts.Workers = 10
	}
	if opts.PollInterval <= 0 {
		opts.PollInterval = 100 * time.Millisecond
	}
	if opts.ShutdownTimeout <= 0 {
		opts.ShutdownTimeout = 30 * time.Second
	}
	if opts.Backoff == nil {
		opts.Backoff = worker.Backoff
	}
	if _, err := r.Status(ctx, id); err != nil {
		return err
	}
	if opts.LeaseDuration <= 0 {
		opts.LeaseDuration = 30 * time.Second
	}
	if opts.LeaseDuration < 30*time.Millisecond {
		return errors.New("lease duration must be at least 30ms")
	}
	if _, err := r.Refresh(ctx, id); err != nil {
		return err
	}

	workCtx, cancelWork := context.WithCancel(context.WithoutCancel(ctx))
	defer cancelWork()
	stopCtx, cancelStop := context.WithCancel(ctx)
	defer cancelStop()
	// Bound draining even while an external source is unresponsive.
	drainDone := make(chan struct{})
	defer close(drainDone)
	go func() {
		select {
		case <-stopCtx.Done():
		case <-drainDone:
			return
		}
		timer := time.NewTimer(opts.ShutdownTimeout)
		defer timer.Stop()
		select {
		case <-timer.C:
			cancelWork()
		case <-drainDone:
		}
	}()
	if opts.MaxDuration > 0 {
		if err := r.expire(ctx, id, opts.MaxDuration); err != nil {
			return err
		}
		go func() {
			ticker := time.NewTicker(time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-drainDone:
					return
				case <-ticker.C:
					check, cancel := context.WithTimeout(workCtx, 3*time.Second)
					err := r.expire(check, id, opts.MaxDuration)
					cancel()
					if err != nil && workCtx.Err() == nil {
						slog.Warn("scan budget check failed", "scan_id", id, "error", err)
					}
				}
			}
		}()
	}
	handler := &crawlHandler{repo: r, scanID: id, registry: registry, stats: opts.Stats}
	var wg sync.WaitGroup
	errCh := make(chan error, opts.Workers)
	for i := 0; i < opts.Workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for stopCtx.Err() == nil {
				j, found, err := r.claimWithLease(stopCtx, id, opts.LeaseDuration)
				if err != nil {
					if stopCtx.Err() == nil {
						errCh <- err
						cancelStop()
					}
					return
				}
				if !found {
					s, err := r.Refresh(stopCtx, id)
					if err != nil {
						if stopCtx.Err() == nil {
							errCh <- err
							cancelStop()
						}
						return
					}
					if s.Pending+s.Running == 0 {
						return
					}
					timer := time.NewTimer(opts.PollInterval)
					select {
					case <-stopCtx.Done():
						timer.Stop()
						return
					case <-timer.C:
					}
					continue
				}
				if _, err = r.handleLeased(workCtx, handler, j, opts.LeaseDuration); err != nil {
					if errors.Is(err, ErrLeaseLost) {
						continue
					}
					if workCtx.Err() != nil {
						errCh <- workCtx.Err()
						cancelStop()
						return
					}
					var p Payload
					// A malformed durable payload still exhausts its retry budget and is
					// represented as unresolved with the original parsing error.
					_ = json.Unmarshal(j.Payload, &p)
					delay := opts.Backoff(j.Attempts + 1)
					if errors.Is(err, ErrWorkLimit) {
						j.Attempts = j.MaxAttempts - 1
					}
					var sourceError *auditor.RegistryHTTPError
					if errors.As(err, &sourceError) && sourceError.RetryAfter > delay {
						delay = sourceError.RetryAfter
					}
					if err = r.fail(workCtx, id, j, p, err, delay); err != nil {
						if errors.Is(err, ErrLeaseLost) {
							continue
						}
						errCh <- err
						cancelStop()
						return
					}
				}
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		if err != nil {
			return err
		}
	}
	cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := r.Refresh(cleanup, id)
	return err
}

type crawlHandler struct {
	repo     *Repository
	scanID   string
	registry auditor.RegistryClient
	stats    *RunStats
}

var _ job.Handler = (*crawlHandler)(nil)

// Handle fetches outside the transaction and commits graph, unique child work,
// and parent completion together. It never sends children to a worker channel.
func (h *crawlHandler) Handle(ctx context.Context, j job.Job) ([]job.Job, error) {
	var p Payload
	if err := json.Unmarshal(j.Payload, &p); err != nil {
		return nil, fmt.Errorf("parse scan job: %w", err)
	}
	var meta *auditor.PackageMetadata
	var err error
	if _, exact := ms.StrictNewVersion(p.Version); exact == nil && h.repo != nil {
		meta, err = h.repo.cachedMetadata(ctx, h.scanID, p.Name, p.Version)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
	}
	if meta == nil {
		if h.repo != nil {
			tag, err := h.repo.pool.Exec(ctx, `UPDATE jobs SET metadata_fetches=metadata_fetches+1 WHERE id=$1 AND lease_token=$2 AND status='running' AND lease_until>clock_timestamp()`, j.ID, j.ClaimToken)
			if err != nil {
				return nil, err
			}
			if tag.RowsAffected() != 1 {
				return nil, ErrLeaseLost
			}
		}
		meta, err = h.registry.FetchPackage(ctx, p.Name, p.Version)
		if err != nil {
			return nil, err
		}
	}
	if meta == nil || meta.Name != p.Name {
		return nil, errors.New("registry returned a mismatched package identity")
	}
	if _, err := ms.StrictNewVersion(meta.Version); err != nil {
		return nil, fmt.Errorf("registry returned a non-exact version: %w", err)
	}
	if _, err := ms.StrictNewVersion(p.Version); err == nil && meta.Version != p.Version {
		return nil, errors.New("registry returned a different version for an exact request")
	}
	started := time.Now()
	err = h.repo.commit(ctx, h.scanID, j, p, meta)
	if err == nil && h.stats != nil {
		h.stats.CommitCount.Add(1)
		h.stats.CommitNanoseconds.Add(time.Since(started).Nanoseconds())
	}
	return nil, err
}

func (r *Repository) handleLeased(ctx context.Context, h job.Handler, j job.Job, ttl time.Duration) ([]job.Job, error) {
	work, cancel := context.WithCancel(ctx)
	defer cancel()
	stopped := make(chan struct{})
	heartbeatDone := make(chan error, 1)
	go func() {
		ticker := time.NewTicker(ttl / 3)
		defer ticker.Stop()
		for {
			select {
			case <-stopped:
				heartbeatDone <- nil
				return
			case <-work.Done():
				heartbeatDone <- work.Err()
				return
			case <-ticker.C:
				if err := r.heartbeat(work, j, ttl); err != nil {
					cancel()
					heartbeatDone <- err
					return
				}
			}
		}
	}()
	started := time.Now()
	children, err := h.Handle(work, j)
	slog.Info("scan job processed", "job_id", j.ID, "duration_ms", time.Since(started).Milliseconds(), "attempt", j.Attempts, "error", err)
	close(stopped)
	heartbeatErr := <-heartbeatDone
	if err == nil {
		return children, nil
	} // commit completed while the heartbeat stopped
	if heartbeatErr != nil && errors.Is(heartbeatErr, ErrLeaseLost) {
		return nil, ErrLeaseLost
	}
	return nil, err
}
