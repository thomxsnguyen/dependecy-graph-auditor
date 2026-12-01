//go:build integration

package scan

import (
	"context"
	"errors"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/auditor"
	"testing"
	"time"
)

func TestExpiredOwnerCannotHeartbeatCommitOrFail(t *testing.T) {
	r, _, _ := testDB(t)
	ctx := context.Background()
	id := create(t, r, Request{Name: "p", Version: "1.0.0"})
	stale, ok, err := r.claimWithLease(ctx, id, time.Second)
	if err != nil || !ok {
		t.Fatal(err)
	}
	if _, err = r.pool.Exec(ctx, `UPDATE jobs SET lease_until=clock_timestamp()-interval '1 second' WHERE id=$1`, stale.ID); err != nil {
		t.Fatal(err)
	}
	replacement, ok, err := r.claimWithLease(ctx, id, time.Second)
	if err != nil || !ok || replacement.ClaimToken == stale.ClaimToken {
		t.Fatalf("replacement: %v %v", ok, err)
	}
	p := Payload{Name: "p", Version: "1.0.0", Kind: "root"}
	m := meta("p", "1.0.0", map[string]string{"child": "1.0.0"})
	for _, err := range []error{r.heartbeat(ctx, stale, time.Second), r.commit(ctx, id, stale, p, &m), r.fail(ctx, id, stale, p, errors.New("stale failure"), 0)} {
		if !errors.Is(err, ErrLeaseLost) {
			t.Fatalf("stale owner accepted: %v", err)
		}
	}
	g, _ := r.Graph(ctx, id)
	if len(g.Nodes) != 0 {
		t.Fatal("stale graph persisted")
	}
	if err = r.commit(ctx, id, replacement, p, &m); err != nil {
		t.Fatal(err)
	}
	g, _ = r.Graph(ctx, id)
	if len(g.Nodes) != 1 {
		t.Fatal(g)
	}
}
func TestHeartbeatKeepsSlowWorkOwned(t *testing.T) {
	r, _, _ := testDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	id := create(t, r, Request{Name: "p", Version: "1.0.0"})
	entered := make(chan struct{})
	released := make(chan struct{})
	done := make(chan error, 1)
	reg := registryFunc(func(ctx context.Context, n, v string) (*auditor.PackageMetadata, error) {
		close(entered)
		select {
		case <-released:
			m := meta(n, v, nil)
			return &m, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	})
	go func() {
		done <- r.Run(ctx, id, reg, RunOptions{Workers: 1, LeaseDuration: 300 * time.Millisecond, PollInterval: time.Millisecond})
	}()
	<-entered
	time.Sleep(650 * time.Millisecond)
	if _, found, err := r.claim(ctx, id); err != nil || found {
		t.Fatalf("heartbeat work reclaimed: %v %v", found, err)
	}
	close(released)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestTraversalBudgetFencesWorkAndRetainsPartialGraph(t *testing.T) {
	r, _, _ := testDB(t)
	ctx := context.Background()
	id := create(t, r, Request{Name: "p", Version: "1.0.0"})
	j, found, err := r.claim(ctx, id)
	if err != nil || !found {
		t.Fatal(err)
	}
	if _, err = r.pool.Exec(ctx, `UPDATE scans SET started_at=clock_timestamp()-interval '10 minutes' WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	if err = r.expire(ctx, id, time.Minute); err != nil {
		t.Fatal(err)
	}
	if err = r.commit(ctx, id, j, Payload{Name: "p", Version: "1.0.0"}, &auditor.PackageMetadata{Name: "p", Version: "1.0.0"}); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("expired traversal committed: %v", err)
	}
	status, err := r.Refresh(ctx, id)
	if err != nil || status.State != "failed" {
		t.Fatalf("%+v %v", status, err)
	}
	graph, err := r.Graph(ctx, id)
	if err != nil || len(graph.Unresolved) != 1 {
		t.Fatalf("unresolved=%d err=%v", len(graph.Unresolved), err)
	}
}
func TestWorkBudgetDoesNotRetryForever(t *testing.T) {
	r, _, _ := testDB(t)
	r.MaxJobs = 1
	ctx := context.Background()
	id := create(t, r, Request{Name: "p", Version: "1.0.0"})
	reg := registryFunc(func(context.Context, string, string) (*auditor.PackageMetadata, error) {
		return &auditor.PackageMetadata{Name: "p", Version: "1.0.0", Dependencies: map[string]string{"child": "1.0.0"}}, nil
	})
	if err := r.Run(ctx, id, reg, RunOptions{Workers: 1}); err != nil {
		t.Fatal(err)
	}
	s, _ := r.Status(ctx, id)
	if s.DeadLettered != 1 || s.Pending+s.Running != 0 {
		t.Fatal(s)
	}
}
