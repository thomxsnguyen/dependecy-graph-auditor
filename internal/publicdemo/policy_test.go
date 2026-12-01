package publicdemo

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestPublicMutationsAndRateWindow(t *testing.T) {
	p := New(nil, 2, 20, false)
	now := time.Now()
	p.now = func() time.Time { return now }
	if !p.allow("one") || !p.allow("one") || p.allow("one") || !p.allow("two") {
		t.Fatal("client rate window incorrect")
	}
	now = now.Add(time.Minute)
	if !p.allow("one") {
		t.Fatal("window did not reset")
	}
	handler := p.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	for _, path := range []string{"/watchlist", "/api/jobs/id/cancel", "/api/jobs/id/retry", "/api/dlq/1/replay"} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest("POST", path, nil))
		if w.Code != 403 {
			t.Fatalf("mutation exposed: %s %d", path, w.Code)
		}
	}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest("GET", "/scans/id/report", nil))
	if w.Code != 204 {
		t.Fatal("report read blocked")
	}
}
