//go:build integration

package publicdemo

import (
	"context"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/scan"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/testdb"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestQueueAdmissionAndWorkerReadiness(t *testing.T) {
	db := testdb.New(t)
	repo := scan.NewRepository(db)
	p := New(db, 10, 1, false)
	handler := p.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := repo.Create(r.Context(), scan.Request{Name: "p", Version: "1.0.0"}); err != nil {
			t.Error(err)
			w.WriteHeader(500)
			return
		}
		w.WriteHeader(202)
	}))
	for _, want := range []int{202, 429} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest("POST", "/scans", nil))
		if w.Code != want {
			t.Fatalf("admission status=%d body=%s", w.Code, w.Body.String())
		}
	}
	p.RequireWorkers = true
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest("POST", "/scans", nil))
	if w.Code != 503 {
		t.Fatal("missing workers accepted work")
	}
	var count int
	if err := db.QueryRow(context.Background(), `SELECT count(*) FROM scans`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("unbounded admission: %d %v", count, err)
	}
}
