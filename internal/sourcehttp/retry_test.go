package sourcehttp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestTransientRetryAndCancellation(t *testing.T) {
	var count atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if count.Add(1) < 3 {
			w.WriteHeader(503)
			return
		}
		w.Write([]byte(`{}`))
	}))
	defer server.Close()
	req, _ := http.NewRequest("GET", server.URL, nil)
	resp, err := Do(context.Background(), server.Client(), req)
	if err != nil || resp.StatusCode != 200 || count.Load() != 3 {
		t.Fatalf("count=%d err=%v", count.Load(), err)
	}
	resp.Body.Close()
	count.Store(0)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if _, err = Do(ctx, server.Client(), req); err == nil {
		t.Fatal("canceled retry did not stop")
	}
}
func TestLongQuotaWaitIsNotIgnored(t *testing.T) {
	var count int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count++
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(429)
	}))
	defer server.Close()
	req, _ := http.NewRequest("GET", server.URL, nil)
	resp, err := Do(context.Background(), server.Client(), req)
	if err != nil || resp.StatusCode != 429 || count != 1 {
		t.Fatal("quota wait was not retained")
	}
	resp.Body.Close()
}

func TestSourceResponseLimit(t *testing.T) {
	var value map[string]any
	if err := DecodeJSON(strings.NewReader(`{"name":"bounded"}`), 4, &value); err == nil {
		t.Fatal("oversized source accepted")
	}
	if err := DecodeJSON(strings.NewReader(`{"name":"bounded"}`), 100, &value); err != nil {
		t.Fatal(err)
	}
}
