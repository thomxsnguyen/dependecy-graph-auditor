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
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/risk"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/scan"
)

type API struct {
	Repo *scan.Repository
	Risk *risk.Service
}

func (a *API) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /scans", a.submit)
	mux.HandleFunc("GET /scans/{id}", a.status)
	mux.HandleFunc("GET /scans/{id}/report", a.report)
	mux.HandleFunc("GET /scans/{id}/graph", a.graph)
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
		g.Nodes = g.Nodes[:limit]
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
