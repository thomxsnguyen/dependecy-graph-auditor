package risk

import (
	"context"
	"encoding/json"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/scan"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestOSVExactQueryPagesAndNegative(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Package   struct{ Name, Ecosystem string }
			Version   string
			PageToken string `json:"page_token"`
		}
		if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
			t.Error(err)
		}
		if q.Package.Ecosystem != "npm" || q.Version != "1.2.3" {
			t.Errorf("query not exact npm: %+v", q)
		}
		if q.Package.Name == "clean" {
			w.Write([]byte(`{}`))
			return
		}
		if q.PageToken == "next" {
			w.Write([]byte(`{"vulns":[{"id":"GHSA-test","summary":"duplicate"},{"id":"withdrawn","withdrawn":"2020-01-01"}]}`))
			return
		}
		w.Write([]byte(`{"vulns":[{"id":"GHSA-test","summary":"fixture advisory"}],"next_page_token":"next"}`))
	}))
	defer server.Close()
	source := OSV{Client: server.Client(), BaseURL: server.URL}
	a, err := source.Query(context.Background(), "affected", "1.2.3")
	if err != nil || len(a) != 1 || a[0].ID != "GHSA-test" {
		t.Fatalf("%+v %v", a, err)
	}
	a, err = source.Query(context.Background(), "clean", "1.2.3")
	if err != nil || len(a) != 0 {
		t.Fatalf("%+v %v", a, err)
	}
}
func TestOSVFailuresAreNotEmptySuccess(t *testing.T) {
	for _, body := range []string{`null`, `broken`, `{"vulns":[{}]}`, `{"next_page_token":"repeat"}`} {
		t.Run(body, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(body)) }))
			defer server.Close()
			source := OSV{Client: server.Client(), BaseURL: server.URL}
			if _, err := source.Query(context.Background(), "p", "1.0.0"); err == nil {
				t.Fatal("invalid response treated as covered")
			}
		})
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(429) }))
	defer server.Close()
	source := OSV{Client: server.Client(), BaseURL: server.URL}
	if _, err := source.Query(context.Background(), "p", "1.0.0"); err == nil {
		t.Fatal("rate limit treated as covered")
	}
}
func TestCycleSafeMetricsAndPaths(t *testing.T) {
	g := scan.Graph{Nodes: []scan.Node{{Ecosystem: "npm", Name: "r", Version: "1"}, {Ecosystem: "npm", Name: "a", Version: "1"}, {Ecosystem: "npm", Name: "b", Version: "1"}, {Ecosystem: "npm", Name: "s", Version: "1"}}, Edges: []scan.Edge{{FromName: "r", FromVersion: "1", ToName: "a", ToVersion: "1"}, {FromName: "r", FromVersion: "1", ToName: "b", ToVersion: "1"}, {FromName: "a", FromVersion: "1", ToName: "s", ToVersion: "1"}, {FromName: "b", FromVersion: "1", ToName: "s", ToVersion: "1"}, {FromName: "s", FromVersion: "1", ToName: "a", ToVersion: "1"}}}
	m, p := GraphMetrics(g, scan.Status{RootName: "r", RequestedVersion: "1"})
	if m.UniquePackages != 4 || m.Depth != 2 || m.MaxFanOut != 2 || m.SharedDependencies != 2 || !m.Cyclic || len(p["s@1"]) != 3 {
		t.Fatalf("%+v %+v", m, p)
	}
}
