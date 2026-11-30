// Package api provides the on-demand scan HTTP contract.
package api

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/monitor"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/risk"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/scan"
)

type API struct {
	Monitor *monitor.Service
	Repo    *scan.Repository
	Risk    *risk.Service
}

func (a *API) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /scans", a.submit)
	mux.HandleFunc("GET /scans/{id}", a.status)
	mux.HandleFunc("GET /scans/{id}/report", a.report)
	mux.HandleFunc("GET /scans/{id}/graph", a.graph)
	if a.Monitor != nil {
		mux.HandleFunc("POST /watchlist", a.addWatch)
		mux.HandleFunc("GET /watchlist", a.listWatches)
		mux.HandleFunc("DELETE /watchlist/{id}", a.removeWatch)
		mux.HandleFunc("GET /history", a.history)
		mux.HandleFunc("GET /scans/{id}/changes", a.changes)
		mux.HandleFunc("GET /compare", a.compare)
		mux.HandleFunc("GET /metrics", a.metrics)
	}
	return mux
}
func JSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func Error(w http.ResponseWriter, status int, code, message string) {
	JSON(w, status, map[string]any{"error": map[string]string{"code": code, "message": message}})
}
func failure(w http.ResponseWriter, err error) {
	if errors.Is(err, pgx.ErrNoRows) {
		Error(w, 404, "not_found", "scan not found")
		return
	}
	slog.Error("API storage error", "error", err)
	Error(w, 500, "internal_error", "storage operation failed")
}
func Decode(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		var oversized *http.MaxBytesError
		if errors.As(err, &oversized) {
			Error(w, 413, "body_too_large", "request body exceeds 4096 bytes")
		} else {
			Error(w, 400, "invalid_json", "expected one JSON object with documented fields")
		}
		return false
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		Error(w, 400, "invalid_json", "expected one JSON object")
		return false
	}
	return true
}
func (a *API) submit(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Package string `json:"package"`
		Version string `json:"version"`
	}
	if !Decode(w, r, &body) {
		return
	}
	req := scan.Request{Name: body.Package, Version: body.Version}
	if err := scan.Validate(req); err != nil {
		Error(w, 400, "invalid_package", err.Error())
		return
	}
	id, err := a.Repo.Create(r.Context(), req)
	if err != nil {
		failure(w, err)
		return
	}
	w.Header().Set("Location", "/scans/"+id)
	JSON(w, 202, map[string]string{"id": id, "status": "queued"})
}
func (a *API) status(w http.ResponseWriter, r *http.Request) {
	s, err := a.Repo.Status(r.Context(), r.PathValue("id"))
	if err != nil {
		failure(w, err)
		return
	}
	stage := "pending"
	if report, err := a.Risk.Load(r.Context(), s.ID); err == nil {
		s.State = report.Status
		if !report.FinishedAt.IsZero() {
			s.FinishedAt = &report.FinishedAt
		}
		data, _ := json.Marshal(report.Coverage)
		s.Coverage = data
		stage = "completed"
	} else if !errors.Is(err, pgx.ErrNoRows) {
		failure(w, err)
		return
	} else if s.State == "completed" || s.State == "partial" {
		s.State = "running"
	}
	JSON(w, 200, struct {
		scan.Status
		Analysis string `json:"analysis"`
	}{s, stage})
}
func (a *API) report(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := a.Repo.Status(r.Context(), id); err != nil {
		failure(w, err)
		return
	}
	report, err := a.Risk.Load(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		JSON(w, 202, map[string]string{"status": "pending"})
		return
	}
	if err != nil {
		failure(w, err)
		return
	}
	total := len(report.Findings)
	if total > 1000 {
		report.Findings = report.Findings[:1000]
	}
	// Raw source observations stay in PostgreSQL; the API returns finding evidence.
	report.Sources = nil
	JSON(w, 200, struct {
		risk.Report
		Truncated bool `json:"truncated"`
		Total     int  `json:"total_findings"`
	}{report, total > 1000, total})
}
func (a *API) graph(w http.ResponseWriter, r *http.Request) {
	limit := 200
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 1000 {
			Error(w, 400, "invalid_limit", "limit must be between 1 and 1000")
			return
		}
		limit = n
	}
	g, err := a.Repo.Graph(r.Context(), r.PathValue("id"))
	if err != nil {
		failure(w, err)
		return
	}
	totalNodes, totalEdges := len(g.Nodes), len(g.Edges)
	truncated := len(g.Nodes) > limit || len(g.Edges) > limit || len(g.Unresolved) > limit
	if len(g.Nodes) > limit {
		status, err := a.Repo.Status(r.Context(), r.PathValue("id"))
		if err != nil {
			failure(w, err)
			return
		}
		root := status.RootName + "@" + status.RequestedVersion
		if status.LocalRoot {
			root = status.RootName + "@"
		}
		byID := map[string]scan.Node{}
		adj := map[string][]string{}
		for _, n := range g.Nodes {
			byID[n.Name+"@"+n.Version] = n
		}
		for _, e := range g.Edges {
			from := e.FromName + "@" + e.FromVersion
			adj[from] = append(adj[from], e.ToName+"@"+e.ToVersion)
		}
		nodes := []scan.Node{}
		seen := map[string]bool{}
		queue := []string{root}
		for len(queue) > 0 && len(nodes) < limit {
			key := queue[0]
			queue = queue[1:]
			if seen[key] {
				continue
			}
			seen[key] = true
			if n, ok := byID[key]; ok {
				nodes = append(nodes, n)
				queue = append(queue, adj[key]...)
			}
		}
		g.Nodes = nodes
	}
	// Graph consumers need identities/relationships; raw dependency maps are
	// persisted evidence, not an unbounded second graph nested in each node.
	for i := range g.Nodes {
		g.Nodes[i].Metadata.Dependencies = nil
	}
	selected := map[string]bool{}
	for _, n := range g.Nodes {
		selected[n.Name+"@"+n.Version] = true
	}
	edges := []scan.Edge{}
	for _, e := range g.Edges {
		if selected[e.FromName+"@"+e.FromVersion] && selected[e.ToName+"@"+e.ToVersion] && len(edges) < limit {
			edges = append(edges, e)
		}
	}
	g.Edges = edges
	if len(g.Unresolved) > limit {
		g.Unresolved = g.Unresolved[:limit]
	}
	JSON(w, 200, struct {
		scan.Graph
		Truncated  bool `json:"truncated"`
		TotalNodes int  `json:"total_nodes"`
		TotalEdges int  `json:"total_edges"`
	}{g, truncated, totalNodes, totalEdges})
}

func (a *API) addWatch(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Package  string `json:"package"`
		Version  string `json:"version"`
		Interval int    `json:"interval_seconds"`
	}
	if !Decode(w, r, &body) {
		return
	}
	if err := scan.Validate(scan.Request{Name: body.Package, Version: body.Version}); err != nil {
		Error(w, 400, "invalid_package", err.Error())
		return
	}
	if body.Interval < 60 || body.Interval > 31536000 {
		Error(w, 400, "invalid_interval", "interval_seconds must be between 60 and 31536000")
		return
	}
	id, err := a.Monitor.Add(r.Context(), body.Package, body.Version, body.Interval)
	if err != nil {
		var pg *pgconn.PgError
		if errors.As(err, &pg) && pg.Code == "23505" {
			Error(w, 409, "already_watched", "this package/version is already watched")
			return
		}
		failure(w, err)
		return
	}
	JSON(w, 201, map[string]string{"id": id})
}
func (a *API) listWatches(w http.ResponseWriter, r *http.Request) {
	list, err := a.Monitor.List(r.Context())
	if err != nil {
		failure(w, err)
		return
	}
	JSON(w, 200, list)
}
func (a *API) removeWatch(w http.ResponseWriter, r *http.Request) {
	if err := a.Monitor.Remove(r.Context(), r.PathValue("id")); err != nil {
		failure(w, err)
		return
	}
	w.WriteHeader(204)
}
func (a *API) history(w http.ResponseWriter, r *http.Request) {
	list, err := a.Monitor.History(r.Context(), r.URL.Query().Get("package"), r.URL.Query().Get("version"))
	if err != nil {
		failure(w, err)
		return
	}
	JSON(w, 200, list)
}
func (a *API) changes(w http.ResponseWriter, r *http.Request) {
	c, err := a.Monitor.Changes(r.Context(), r.PathValue("id"))
	if err != nil {
		failure(w, err)
		return
	}
	JSON(w, 200, c)
}
func (a *API) compare(w http.ResponseWriter, r *http.Request) {
	left, err := a.Risk.Load(r.Context(), r.URL.Query().Get("left"))
	if err != nil {
		failure(w, err)
		return
	}
	right, err := a.Risk.Load(r.Context(), r.URL.Query().Get("right"))
	if err != nil {
		failure(w, err)
		return
	}
	left.Sources = nil
	right.Sources = nil
	changes := monitor.Compare(left, right)
	if right.Status != "completed" {
		changes.Removed = nil
	}
	left.Findings = nil
	right.Findings = nil
	JSON(w, 200, map[string]any{"left": left, "right": right, "changes": changes})
}
func (a *API) metrics(w http.ResponseWriter, r *http.Request) {
	m, err := a.Monitor.Metrics(r.Context())
	if err != nil {
		failure(w, err)
		return
	}
	JSON(w, 200, m)
}
