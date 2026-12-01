package risk

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/sourcehttp"
	"io"
	"net/http"
	"time"
)

// OSV queries exact npm versions. Pagination is required for complete coverage.
// Any failed/malformed page discards the result and records unknown coverage.
type OSV struct {
	Client  *http.Client
	BaseURL string
}

func NewOSV() *OSV {
	return &OSV{Client: &http.Client{Timeout: 15 * time.Second}, BaseURL: "https://api.osv.dev"}
}
func (o *OSV) Query(ctx context.Context, name, version string) ([]Advisory, error) {
	out := []Advisory{}
	seen := map[string]bool{}
	ids := map[string]bool{}
	token := ""
	for page := 0; page < 100; page++ {
		data, _ := json.Marshal(map[string]any{"package": map[string]string{"name": name, "ecosystem": "npm"}, "version": version, "page_token": token})
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, o.BaseURL+"/v1/query", bytes.NewReader(data))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := sourcehttp.Do(ctx, o.Client, req)
		if err != nil {
			return nil, err
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		resp.Body.Close()
		if err != nil {
			return nil, err
		}
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("OSV HTTP %d (Retry-After: %s)", resp.StatusCode, resp.Header.Get("Retry-After"))
		}
		var doc struct {
			Vulns []Advisory `json:"vulns"`
			Next  string     `json:"next_page_token"`
		}
		if err = json.Unmarshal(body, &doc); err != nil {
			return nil, fmt.Errorf("OSV malformed response: %w", err)
		}
		if bytes.Equal(bytes.TrimSpace(body), []byte("null")) {
			return nil, errors.New("OSV null response")
		}
		for _, a := range doc.Vulns {
			if a.ID == "" {
				return nil, errors.New("OSV advisory missing identity")
			}
			if a.Withdrawn == "" && !ids[a.ID] {
				ids[a.ID] = true
				out = append(out, a)
			}
		}
		if doc.Next == "" {
			return out, nil
		}
		if seen[doc.Next] {
			return nil, errors.New("OSV repeated page token")
		}
		seen[doc.Next] = true
		token = doc.Next
	}
	return nil, errors.New("OSV pagination limit exceeded")
}
