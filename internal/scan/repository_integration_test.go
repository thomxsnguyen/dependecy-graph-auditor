//go:build integration

package scan

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/auditor"
)

func testDB(t *testing.T) (*Repository, string, string) {
	t.Helper()
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		url = "postgres://postgres:postgres@localhost:5432/jobqueue?sslmode=disable"
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	if err = admin.Ping(ctx); err != nil {
		admin.Close()
		t.Fatalf("PostgreSQL required: %v", err)
	}
	schema := fmt.Sprintf("m1_%d", time.Now().UnixNano())
	if _, err = admin.Exec(ctx, "CREATE SCHEMA "+pgx.Identifier{schema}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	pool := schemaPool(t, url, schema)
	_, file, _, _ := runtime.Caller(0)
	migrations, err := filepath.Glob(filepath.Join(filepath.Dir(file), "../../db/migrations/*.sql"))
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range migrations {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = pool.Exec(ctx, string(data)); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		pool.Close()
		_, _ = admin.Exec(ctx, "DROP SCHEMA "+pgx.Identifier{schema}.Sanitize()+" CASCADE")
		admin.Close()
	})
	return NewRepository(pool), url, schema
}
func schemaPool(t *testing.T, url, schema string) *pgxpool.Pool {
	t.Helper()
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	cfg.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
	p, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

type fixture map[string]auditor.PackageMetadata

func (f fixture) FetchPackage(_ context.Context, name, version string) (*auditor.PackageMetadata, error) {
	m, ok := f[name+"@"+version]
	if !ok {
		return nil, fmt.Errorf("fixture missing %s@%s", name, version)
	}
	return &m, nil
}
func meta(name, version string, deps map[string]string) auditor.PackageMetadata {
	return auditor.PackageMetadata{Name: name, Version: version, License: "MIT", Dependencies: deps}
}
func run(t *testing.T, r *Repository, id string, f auditor.RegistryClient) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := r.Run(ctx, id, f, RunOptions{Workers: 4, PollInterval: time.Millisecond, Backoff: func(int) time.Duration { return 0 }}); err != nil {
		t.Fatal(err)
	}
	s, err := r.Status(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if s.Pending+s.Running > 0 {
		t.Fatalf("unfinished: %+v", s)
	}
}
func create(t *testing.T, r *Repository, req Request) string {
	t.Helper()
	id, err := r.Create(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestPinnedGraphCyclesDiamondsVersionsAndIsolation(t *testing.T) {
	r, _, _ := testDB(t)
	ctx := context.Background()
	f := fixture{
		"root@1.0.0":   meta("root", "1.0.0", map[string]string{"a": "^1", "b": "1.0.0"}),
		"a@^1":         meta("a", "1.2.0", map[string]string{"shared": "1.0.0", "root": "1.0.0"}),
		"b@1.0.0":      meta("b", "1.0.0", map[string]string{"shared": "1.0.0", "a": "2.0.0"}),
		"shared@1.0.0": meta("shared", "1.0.0", nil),
		"a@2.0.0":      meta("a", "2.0.0", nil),
	}
	id := create(t, r, Request{Name: "root", Version: "1.0.0"})
	run(t, r, id, f)
	g, err := r.Graph(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Nodes) != 5 || len(g.Edges) != 6 || len(g.Unresolved) != 0 {
		t.Fatalf("unexpected graph: %+v", g)
	}
	nodes := map[string]bool{}
	for _, n := range g.Nodes {
		nodes[n.Name+"@"+n.Version] = true
		if n.ObservedAt.IsZero() {
			t.Fatal("missing observation time")
		}
	}
	foundRange := false
	for _, e := range g.Edges {
		if !nodes[e.FromName+"@"+e.FromVersion] || !nodes[e.ToName+"@"+e.ToVersion] {
			t.Fatalf("disconnected edge: %+v", e)
		}
		if e.DeclaredRange == "^1" && e.ToVersion == "1.2.0" {
			foundRange = true
		}
	}
	if !foundRange {
		t.Fatal("declared range lost")
	}
	second := create(t, r, Request{Name: "root", Version: "1.0.0"})
	f["root@1.0.0"] = meta("root", "1.0.0", nil)
	run(t, r, second, f)
	g2, _ := r.Graph(ctx, second)
	g1, _ := r.Graph(ctx, id)
	if len(g2.Nodes) != 1 || len(g1.Nodes) != 5 {
		t.Fatal("scans not isolated")
	}
	if !g1.Nodes[0].ObservedAt.Equal(g.Nodes[0].ObservedAt) {
		t.Fatal("historical metadata changed")
	}
	// Duplicate delivery must not duplicate graph rows or child work.
	var jID string
	var payload []byte
	if err = r.pool.QueryRow(ctx, `SELECT id,payload FROM jobs WHERE scan_id=$1 LIMIT 1`, id).Scan(&jID, &payload); err != nil {
		t.Fatal(err)
	}
	var p Payload
	_ = json.Unmarshal(payload, &p)
	j, _, _ := r.claim(ctx, id)
	j.ID = jID
	if err = r.pool.QueryRow(ctx, `SELECT lease_token FROM jobs WHERE id=$1`, jID).Scan(&j.ClaimToken); err != nil {
		t.Fatal(err)
	}
	if err = r.commit(ctx, id, j, p, &auditor.PackageMetadata{Name: p.Name, Version: "1.0.0"}); err != nil {
		t.Fatal(err)
	}
	g1, _ = r.Graph(ctx, id)
	if len(g1.Edges) != 6 {
		t.Fatal("duplicate commit changed edges")
	}
}

func TestLocalRootAndQueueSaturation(t *testing.T) {
	r, _, _ := testDB(t)
	req := Request{Name: "local-project", Local: true}
	f := fixture{}
	// More roots than the legacy 100-entry buffer, and fan-out beyond that
	// capacity as well. No worker may block trying to enqueue children.
	for i := 0; i < 130; i++ {
		name := fmt.Sprintf("dep-%03d", i)
		req.Dependencies = append(req.Dependencies, Dependency{Name: name, Range: "^1", Kind: "development"})
		f[name+"@^1"] = meta(name, "1.0.0", map[string]string{"shared": "1.0.0"})
	}
	f["shared@1.0.0"] = meta("shared", "1.0.0", nil)
	id := create(t, r, req)
	run(t, r, id, f)
	g, err := r.Graph(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Nodes) != 132 || len(g.Edges) != 260 {
		t.Fatalf("nodes=%d edges=%d", len(g.Nodes), len(g.Edges))
	}
	rootEdges := 0
	for _, e := range g.Edges {
		if e.FromName == "local-project" {
			rootEdges++
			if e.Kind != "development" || e.DeclaredRange != "^1" || e.ToVersion != "1.0.0" {
				t.Fatal(e)
			}
		}
	}
	if rootEdges != 130 {
		t.Fatalf("root edges=%d", rootEdges)
	}
}

func TestAtomicRollbackAndRetry(t *testing.T) {
	r, _, _ := testDB(t)
	ctx := context.Background()
	id := create(t, r, Request{Name: "root", Version: "1.0.0"})
	j, found, err := r.claim(ctx, id)
	if err != nil || !found {
		t.Fatal(err)
	}
	// Fail child insertion, after the package observation has been written.
	_, err = r.pool.Exec(ctx, `CREATE FUNCTION reject_child() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.payload->>'Name'='child' THEN RAISE EXCEPTION 'injected child failure'; END IF; RETURN NEW; END $$;
 CREATE TRIGGER reject_child BEFORE INSERT ON jobs FOR EACH ROW EXECUTE FUNCTION reject_child()`)
	if err != nil {
		t.Fatal(err)
	}
	p := Payload{Name: "root", Version: "1.0.0", Kind: "root"}
	m := meta("root", "1.0.0", map[string]string{"child": "1.0.0"})
	if err = r.commit(ctx, id, j, p, &m); err == nil {
		t.Fatal("expected rollback")
	}
	g, _ := r.Graph(ctx, id)
	s, _ := r.Status(ctx, id)
	if len(g.Nodes) != 0 || s.Running != 1 || s.Completed != 0 || s.Pending != 0 {
		t.Fatalf("partial transaction leaked: %+v %+v", g, s)
	}
	_, err = r.pool.Exec(ctx, `DROP TRIGGER reject_child ON jobs`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = r.pool.Exec(ctx, `UPDATE jobs SET lease_until=clock_timestamp()-interval '1 second' WHERE id=$1`, j.ID); err != nil {
		t.Fatal(err)
	}
	run(t, r, id, fixture{"root@1.0.0": m, "child@1.0.0": meta("child", "1.0.0", nil)})
	g, _ = r.Graph(ctx, id)
	if len(g.Nodes) != 2 || len(g.Edges) != 1 {
		t.Fatal(g)
	}
}

type registryFunc func(context.Context, string, string) (*auditor.PackageMetadata, error)

func (f registryFunc) FetchPackage(ctx context.Context, n, v string) (*auditor.PackageMetadata, error) {
	return f(ctx, n, v)
}

func TestRetryExhaustionAndUnknownCoverage(t *testing.T) {
	for _, local := range []bool{false, true} {
		t.Run(fmt.Sprint(local), func(t *testing.T) {
			r, _, _ := testDB(t)
			ctx := context.Background()
			req := Request{Name: "missing", Version: "1.0.0"}
			if local {
				req = Request{Name: "project", Local: true, Dependencies: []Dependency{{Name: "good", Range: "1.0.0", Kind: "production"}, {Name: "missing", Range: "^1", Kind: "production"}}}
			}
			id := create(t, r, req)
			if _, err := r.pool.Exec(ctx, `UPDATE jobs SET max_attempts=2 WHERE scan_id=$1`, id); err != nil {
				t.Fatal(err)
			}
			var failures atomic.Int64
			reg := registryFunc(func(_ context.Context, n, v string) (*auditor.PackageMetadata, error) {
				if n == "good" {
					m := meta(n, v, nil)
					return &m, nil
				}
				failures.Add(1)
				return nil, errors.New("source unavailable")
			})
			run(t, r, id, reg)
			g, _ := r.Graph(ctx, id)
			s, _ := r.Status(ctx, id)
			want := "failed"
			if local {
				want = "partial"
			}
			if s.State != want || s.DeadLettered != 1 || len(g.Unresolved) != 1 || failures.Load() != 2 {
				t.Fatalf("status=%+v unresolved=%+v failures=%d", s, g.Unresolved, failures.Load())
			}
			if strings.Contains(string(s.Coverage), `"security": "complete"`) {
				t.Fatal("security coverage fabricated")
			}
			if g.Unresolved[0].Name != "missing" {
				t.Fatal(g)
			}
			var dlq int
			if err := r.pool.QueryRow(ctx, `SELECT count(*) FROM dlq`).Scan(&dlq); err != nil || dlq != 1 {
				t.Fatalf("dlq=%d err=%v", dlq, err)
			}
		})
	}
}

func TestHealthyLeaseNotReclaimedByConcurrentStartup(t *testing.T) {
	r, _, _ := testDB(t)
	id := create(t, r, Request{Name: "root", Version: "1.0.0"})
	entered := make(chan struct{})
	release := make(chan struct{})
	result := make(chan error, 1)
	reg := registryFunc(func(context.Context, string, string) (*auditor.PackageMetadata, error) {
		close(entered)
		<-release
		m := meta("root", "1.0.0", nil)
		return &m, nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	go func() { result <- r.Run(ctx, id, reg, RunOptions{Workers: 1}) }()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("executor never entered")
	}
	var token string
	if err := r.pool.QueryRow(ctx, `SELECT lease_token FROM jobs WHERE scan_id=$1`, id).Scan(&token); err != nil {
		t.Fatal(err)
	}
	second, stop := context.WithCancel(ctx)
	other := make(chan error, 1)
	go func() { other <- r.Run(second, id, reg, RunOptions{Workers: 1}) }()
	time.Sleep(30 * time.Millisecond)
	stop()
	if err := <-other; err != nil {
		t.Fatal(err)
	}
	var current string
	if err := r.pool.QueryRow(ctx, `SELECT lease_token FROM jobs WHERE scan_id=$1`, id).Scan(&current); err != nil {
		t.Fatal(err)
	}
	if token != current {
		t.Fatal("healthy work reclaimed")
	}
	close(release)
	if err := <-result; err != nil {
		t.Fatal(err)
	}
}

func TestRestartProcessHelper(t *testing.T) {
	if os.Getenv("M1_HELPER") != "1" {
		return
	}
	pool := schemaPool(t, os.Getenv("M1_URL"), os.Getenv("M1_SCHEMA"))
	defer pool.Close()
	r := NewRepository(pool)
	reg := registryFunc(func(_ context.Context, n, v string) (*auditor.PackageMetadata, error) {
		if n == "child" {
			fmt.Println("READY")
			select {}
		}
		m := meta(n, v, map[string]string{"child": "1.0.0"})
		return &m, nil
	})
	if err := r.Run(context.Background(), os.Getenv("M1_SCAN"), reg, RunOptions{Workers: 1, LeaseDuration: 150 * time.Millisecond}); err != nil {
		t.Fatal(err)
	}
}
func TestKilledWorkerPreservesGraphAndChildren(t *testing.T) {
	r, url, schema := testDB(t)
	ctx := context.Background()
	id := create(t, r, Request{Name: "root", Version: "1.0.0"})
	cmd := exec.Command(os.Args[0], "-test.run=^TestRestartProcessHelper$")
	cmd.Env = append(os.Environ(), "M1_HELPER=1", "M1_URL="+url, "M1_SCHEMA="+schema, "M1_SCAN="+id)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	ready := make(chan bool, 1)
	go func() { scanner := bufio.NewScanner(stdout); ready <- scanner.Scan() && scanner.Text() == "READY" }()
	select {
	case ok := <-ready:
		if !ok {
			t.Fatal("helper not ready")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("helper timeout")
	}
	before, err := r.Graph(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if len(before.Nodes) != 1 {
		t.Fatal(before)
	}
	if err = cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	run(t, r, id, fixture{"child@1.0.0": meta("child", "1.0.0", nil)})
	after, _ := r.Graph(ctx, id)
	if len(after.Nodes) != 2 || len(after.Edges) != 1 {
		t.Fatal(after)
	}
	for _, n := range after.Nodes {
		if n.Name == "root" && !n.ObservedAt.Equal(before.Nodes[0].ObservedAt) {
			t.Fatal("committed root observation replaced")
		}
	}
}

func TestGracefulStopPreservesChildFrontier(t *testing.T) {
	r, _, _ := testDB(t)
	id := create(t, r, Request{Name: "root", Version: "1.0.0"})
	entered := make(chan struct{})
	release := make(chan struct{})
	result := make(chan error, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	reg := registryFunc(func(context.Context, string, string) (*auditor.PackageMetadata, error) {
		close(entered)
		<-release
		m := meta("root", "1.0.0", map[string]string{"child": "1.0.0"})
		return &m, nil
	})
	go func() { result <- r.Run(ctx, id, reg, RunOptions{Workers: 1, ShutdownTimeout: time.Second}) }()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("worker not started")
	}
	cancel()
	close(release)
	select {
	case err := <-result:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("drain hung")
	}
	s, _ := r.Status(context.Background(), id)
	g, _ := r.Graph(context.Background(), id)
	if s.Pending != 1 || s.Completed != 1 || s.State != "running" || len(g.Nodes) != 1 {
		t.Fatalf("lost frontier: %+v %+v", s, g)
	}
	run(t, r, id, fixture{"child@1.0.0": meta("child", "1.0.0", nil)})
}

func TestDelayedRetrySurvivesScanRestart(t *testing.T) {
	r, _, _ := testDB(t)
	ctx := context.Background()
	id := create(t, r, Request{Name: "p", Version: "1.0.0"})
	j, found, err := r.claim(ctx, id)
	if err != nil || !found {
		t.Fatal(err)
	}
	var p Payload
	if err = json.Unmarshal(j.Payload, &p); err != nil {
		t.Fatal(err)
	}
	if err = r.fail(ctx, id, j, p, errors.New("temporary failure"), 150*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	var scheduled time.Time
	if err = r.pool.QueryRow(ctx, `SELECT scheduled_at FROM jobs WHERE id=$1`, j.ID).Scan(&scheduled); err != nil {
		t.Fatal(err)
	}
	s, err := r.Refresh(ctx, id)
	if err != nil || s.State != "running" || s.Pending != 1 {
		t.Fatalf("premature completion: %+v %v", s, err)
	}
	reg := registryFunc(func(context.Context, string, string) (*auditor.PackageMetadata, error) {
		if time.Now().Before(scheduled) {
			return nil, errors.New("claimed before available time")
		}
		m := meta("p", "1.0.0", nil)
		return &m, nil
	})
	run(t, r, id, reg)
	var attempts int
	if err = r.pool.QueryRow(ctx, `SELECT attempts FROM jobs WHERE id=$1`, j.ID).Scan(&attempts); err != nil || attempts != 1 {
		t.Fatalf("attempts=%d err=%v", attempts, err)
	}
}

func TestDuplicateFailureDoesNotDuplicateTerminalEvidence(t *testing.T) {
	r, _, _ := testDB(t)
	ctx := context.Background()
	id := create(t, r, Request{Name: "p", Version: "1.0.0"})
	if _, err := r.pool.Exec(ctx, `UPDATE jobs SET max_attempts=1 WHERE scan_id=$1`, id); err != nil {
		t.Fatal(err)
	}
	j, found, err := r.claim(ctx, id)
	if err != nil || !found {
		t.Fatal(err)
	}
	p := Payload{Name: "p", Version: "1.0.0", Kind: "root"}
	for i := 0; i < 2; i++ {
		if err = r.fail(ctx, id, j, p, errors.New("source error"), 0); err != nil {
			t.Fatal(err)
		}
	}
	var count int
	if err = r.pool.QueryRow(ctx, `SELECT count(*) FROM dlq WHERE job_id=$1`, j.ID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("duplicate terminal evidence: %d %v", count, err)
	}
}
