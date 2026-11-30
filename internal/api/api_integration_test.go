//go:build integration

package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/thomxsnguyen/mini-distributed-job-api/internal/auditor"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/engine"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/risk"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/scan"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/testdb"
)

type registryFixture struct{}

func (registryFixture) FetchPackage(_ context.Context, n, v string) (*auditor.PackageMetadata, error) {
	return &auditor.PackageMetadata{Name: n, Version: v}, nil
}

type advisoriesFixture struct{ fail bool }

func (f advisoriesFixture) Query(context.Context, string, string) ([]risk.Advisory, error) {
	if f.fail {
		return nil, errors.New("fixture outage")
	}
	return []risk.Advisory{}, nil
}
func TestScanContractsAndPersistedRestart(t *testing.T) {
	db := testdb.New(t)
	repo := scan.NewRepository(db)
	rs := &risk.Service{DB: db, Repo: repo, Advisories: advisoriesFixture{}, Signals: signalsFixture{}}
	handler := (&API{Repo: repo, Risk: rs}).Handler()
	request := func(method, path, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
		if w.Code != want {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body.String())
		}
		return w
	}
	for _, body := range []string{`{}`, `null`, `{"package":"p","version":"^1"}`, `{"package":"../p","version":"1.0.0"}`, `{"package":"p","version":"1.0.0","extra":true}`, `{} {}`} {
		request("POST", "/scans", body, 400)
	}
	request("POST", "/scans", strings.Repeat(" ", 5000)+"{}", 413)
	request("GET", "/scans/missing", "", 404)
	request("GET", "/scans/missing/report", "", 404)
	request("GET", "/scans/missing/graph", "", 404)
	w := request("POST", "/scans", `{"package":"p","version":"1.0.0"}`, 202)
	var created struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	request("GET", "/scans/"+created.ID, "", 200)
	request("GET", "/scans/"+created.ID+"/report", "", 202)
	e := engine.Engine{DB: db, Repo: repo, Risk: rs, Registry: registryFixture{}}
	if _, err := e.Step(context.Background()); err != nil {
		t.Fatal(err)
	}
	// Recreate service objects to prove responses come from PostgreSQL.
	handler = (&API{Repo: scan.NewRepository(db), Risk: &risk.Service{DB: db, Repo: repo}}).Handler()
	request("GET", "/scans/"+created.ID+"/report", "", 200)
	request("GET", "/scans/"+created.ID+"/graph?limit=1", "", 200)
	request("GET", "/scans/"+created.ID+"/graph?limit=1001", "", 400)
	var status struct {
		Status   string `json:"status"`
		Analysis string `json:"analysis"`
	}
	w = request("GET", "/scans/"+created.ID, "", 200)
	_ = json.Unmarshal(w.Body.Bytes(), &status)
	if status.Status != "completed" || status.Analysis != "completed" {
		t.Fatal(w.Body.String())
	}
	// Unknown advisory coverage must surface partial status, not a clean result.
	rs.Advisories = advisoriesFixture{fail: true}
	handler = (&API{Repo: repo, Risk: rs}).Handler()
	w = request("POST", "/scans", `{"package":"p","version":"2.0.0"}`, 202)
	_ = json.Unmarshal(w.Body.Bytes(), &created)
	if _, err := e.Step(context.Background()); err != nil {
		t.Fatal(err)
	}
	w = request("GET", "/scans/"+created.ID, "", 200)
	_ = json.Unmarshal(w.Body.Bytes(), &status)
	if status.Status != "partial" {
		t.Fatal(w.Body.String())
	}
}

type signalsFixture struct{}

func (signalsFixture) Evaluate(context.Context, scan.Node, time.Time) (risk.Evaluation, error) {
	return risk.Evaluation{Coverage: map[string]risk.Coverage{"maintenance": {State: "complete"}, "release_anomalies": {State: "complete"}}}, nil
}

// A bounded graph must retain its root, even when it sorts after its children.
func TestBoundedGraphKeepsRootAndExactEndpoints(t *testing.T) {
	db := testdb.New(t)
	ctx := context.Background()
	repo := scan.NewRepository(db)
	id, err := repo.Create(ctx, scan.Request{Name: "zroot", Local: true, Dependencies: []scan.Dependency{{Name: "aaa", Range: "1.0.0", Kind: "production"}, {Name: "bbb", Range: "1.0.0", Kind: "production"}}})
	if err != nil {
		t.Fatal(err)
	}
	if err = repo.Run(ctx, id, registryFixture{}, scan.RunOptions{}); err != nil {
		t.Fatal(err)
	}
	handler := (&API{Repo: repo}).Handler()
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest("GET", "/scans/"+id+"/graph?limit=1", nil))
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	var g struct {
		scan.Graph
		Truncated bool `json:"truncated"`
	}
	if err = json.Unmarshal(w.Body.Bytes(), &g); err != nil {
		t.Fatal(err)
	}
	if len(g.Nodes) != 1 || g.Nodes[0].Name != "zroot" || !g.Truncated || len(g.Edges) != 0 {
		t.Fatalf("%+v", g)
	}
}
