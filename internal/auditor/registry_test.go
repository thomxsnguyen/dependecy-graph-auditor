package auditor

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestNpmClientExactVersionAndRange(t *testing.T) {
	paths := []string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		switch r.URL.Path {
		case "/p":
			_, _ = w.Write([]byte(`{"versions":{"1.0.0":{},"1.2.0":{},"2.0.0":{}}}`))
		case "/p/1.0.0":
			_, _ = w.Write([]byte(`{"name":"p","version":"1.0.0","license":"MIT"}`))
		case "/p/1.2.0":
			_, _ = w.Write([]byte(`{"name":"p","version":"1.2.0","dependencies":{"child":"^2"}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	c := &NpmClient{http: server.Client(), baseURL: server.URL}
	m, err := c.FetchPackage(context.Background(), "p", "1.0.0")
	if err != nil || m.Version != "1.0.0" {
		t.Fatalf("%+v %v", m, err)
	}
	if len(paths) != 1 || paths[0] != "/p/1.0.0" {
		t.Fatal(paths)
	}
	m, err = c.FetchPackage(context.Background(), "p", "^1")
	if err != nil || m.Version != "1.2.0" || m.Dependencies["child"] != "^2" {
		t.Fatalf("%+v %v", m, err)
	}
}
func TestNpmClientSourceFailures(t *testing.T) {
	for _, status := range []int{http.StatusTooManyRequests, http.StatusServiceUnavailable, http.StatusNotFound, http.StatusOK} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Retry-After", "2")
				w.WriteHeader(status)
				_, _ = w.Write([]byte(`{malformed`))
			}))
			defer server.Close()
			c := &NpmClient{http: server.Client(), baseURL: server.URL}
			_, err := c.FetchPackage(context.Background(), "p", "1.0.0")
			if err == nil {
				t.Fatal("expected source error")
			}
			if status != http.StatusOK {
				var source *RegistryHTTPError
				if !errors.As(err, &source) || source.Status != status || source.RetryAfter != 2*time.Second {
					t.Fatalf("rate-limit evidence lost: %v", err)
				}
			}
		})
	}
}
func TestNpmClientTimeout(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	defer server.Close()
	c := &NpmClient{http: server.Client(), baseURL: server.URL}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	_, err := c.FetchPackage(ctx, "p", "1.0.0")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("timeout lost: %v", err)
	}
}
