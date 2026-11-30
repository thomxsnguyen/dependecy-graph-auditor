package auditor

import (
	"context"
	"encoding/json"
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

func TestNpmLatestVersion(t *testing.T) {
	for _, tc := range []struct {
		name     string
		versions []string
		want     string
	}{
		{"highest stable", []string{"1.9.0", "1.10.0", "1.2.0"}, "1.10.0"},
		{"prefer stable", []string{"1.0.0", "2.0.0-rc.1"}, "1.0.0"},
		{"prerelease fallback", []string{"2.0.0-rc.1", "2.0.0-rc.2", "broken"}, "2.0.0-rc.2"},
		{"hyphen in build metadata", []string{"1.0.0+build-one", "0.9.0"}, "1.0.0+build-one"},
		{"invalid ignored", []string{"bad", "1.0.0"}, "1.0.0"},
		{"invalid only", []string{"bad"}, ""}, {"empty", nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/@scope/demo" || r.Header.Get("Accept") != "application/vnd.npm.install-v1+json" {
					t.Errorf("request %s headers %v", r.URL.Path, r.Header)
				}
				versions := map[string]any{}
				for _, v := range tc.versions {
					versions[v] = struct{}{}
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"versions": versions})
			}))
			defer server.Close()
			c := &NpmClient{http: server.Client(), baseURL: server.URL}
			got, err := c.LatestVersion(context.Background(), "@scope/demo")
			if got != tc.want || (err != nil) != (tc.want == "") {
				t.Fatalf("got %q err %v want %q", got, err, tc.want)
			}
		})
	}
}

func TestNpmLatestVersionHTTPFailures(t *testing.T) {
	for _, status := range []int{404, 429, 503} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(status) }))
			defer server.Close()
			c := &NpmClient{http: server.Client(), baseURL: server.URL}
			if _, err := c.LatestVersion(context.Background(), "demo"); err == nil {
				t.Fatal("expected failure")
			}
		})
	}
}
