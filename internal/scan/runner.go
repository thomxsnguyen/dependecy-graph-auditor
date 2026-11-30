package scan

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	ms "github.com/Masterminds/semver/v3"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/auditor"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/job"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/worker"
)

type RunOptions struct {
	Workers         int
	PollInterval    time.Duration
	ShutdownTimeout time.Duration
	Backoff         func(int) time.Duration
}

// Run supports one executor per database schema. A session advisory lock is
// acquired BEFORE recovery; concurrent startup fails instead of reclaiming live
// work. This is intentionally not a lease-based multi-process worker system.
// Cancellation stops claims and drains active jobs up to ShutdownTimeout.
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
	conn, err := r.pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	var acquired bool
	err = conn.QueryRow(ctx, `SELECT pg_try_advisory_lock(hashtext(current_schema()),hashtext('scan-runner-m1'))`).Scan(&acquired)
	if err != nil {
		return err
	}
	if !acquired {
		return errors.New("another scan executor is active; M1 supports one executor per schema")
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		// If the lock cannot be explicitly released, close the physical connection;
		// never return a session-level advisory lock to the pool.
		if _, err := conn.Exec(cleanup, `SELECT pg_advisory_unlock(hashtext(current_schema()),hashtext('scan-runner-m1'))`); err != nil {
			_ = conn.Conn().Close(cleanup)
		}
	}()
	if _, err = r.pool.Exec(ctx, `UPDATE jobs SET status='pending' WHERE scan_id=$1 AND type=$2 AND status='running'`, id, jobType); err != nil {
		return err
	}
	if _, err = r.Refresh(ctx, id); err != nil {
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
	handler := &crawlHandler{repo: r, scanID: id, registry: registry}
	var wg sync.WaitGroup
	errCh := make(chan error, opts.Workers)
	for i := 0; i < opts.Workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for stopCtx.Err() == nil {
				j, found, err := r.claim(stopCtx, id)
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
				if _, err = handler.Handle(workCtx, j); err != nil {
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
					var sourceError *auditor.RegistryHTTPError
					if errors.As(err, &sourceError) && sourceError.RetryAfter > delay {
						delay = sourceError.RetryAfter
					}
					if err = r.fail(workCtx, id, j, p, err, delay); err != nil {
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
	_, err = r.Refresh(cleanup, id)
	return err
}

type crawlHandler struct {
	repo     *Repository
	scanID   string
	registry auditor.RegistryClient
}

var _ job.Handler = (*crawlHandler)(nil)

// Handle fetches outside the transaction and commits graph, unique child work,
// and parent completion together. It never sends children to a worker channel.
func (h *crawlHandler) Handle(ctx context.Context, j job.Job) ([]job.Job, error) {
	var p Payload
	if err := json.Unmarshal(j.Payload, &p); err != nil {
		return nil, fmt.Errorf("parse scan job: %w", err)
	}
	meta, err := h.registry.FetchPackage(ctx, p.Name, p.Version)
	if err != nil {
		return nil, err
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
	return nil, h.repo.commit(ctx, h.scanID, j, p, meta)
}
