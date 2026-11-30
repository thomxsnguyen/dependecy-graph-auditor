package scan

import (
	"context"
	"errors"
	"testing"

	"github.com/thomxsnguyen/mini-distributed-job-api/internal/auditor"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/job"
)

type responseRegistry struct {
	meta *auditor.PackageMetadata
	err  error
}

func (r responseRegistry) FetchPackage(context.Context, string, string) (*auditor.PackageMetadata, error) {
	return r.meta, r.err
}

func TestMalformedRegistryResultsCannotCommit(t *testing.T) {
	for _, test := range []struct {
		name    string
		payload string
		reg     responseRegistry
	}{
		{"malformed payload", "{", responseRegistry{}},
		{"source timeout", `{"Name":"p","Version":"1.0.0"}`, responseRegistry{err: context.DeadlineExceeded}},
		{"missing metadata", `{"Name":"p","Version":"1.0.0"}`, responseRegistry{}},
		{"wrong name", `{"Name":"p","Version":"1.0.0"}`, responseRegistry{meta: &auditor.PackageMetadata{Name: "other", Version: "1.0.0"}}},
		{"range identity", `{"Name":"p","Version":"^1"}`, responseRegistry{meta: &auditor.PackageMetadata{Name: "p", Version: "^1"}}},
		{"wrong exact version", `{"Name":"p","Version":"1.0.0"}`, responseRegistry{meta: &auditor.PackageMetadata{Name: "p", Version: "1.0.1"}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			// No repository is provided: invalid source data must fail before writes.
			h := crawlHandler{registry: test.reg}
			_, err := h.Handle(context.Background(), job.Job{Payload: []byte(test.payload)})
			if err == nil {
				t.Fatal("accepted invalid source data")
			}
			if test.reg.err != nil && !errors.Is(err, test.reg.err) {
				t.Fatalf("source error lost: %v", err)
			}
		})
	}
}
func TestInvalidRootRequestsFailBeforeDatabase(t *testing.T) {
	r := NewRepository(nil)
	for _, req := range []Request{
		{Name: "", Version: "1.0.0"},
		{Name: "../bad", Version: "1.0.0"},
		{Name: "p?query", Version: "1.0.0"},
		{Name: "p", Version: "^1"},
		{Name: "p", Version: "latest"},
	} {
		if _, err := r.Create(context.Background(), req); err == nil {
			t.Fatalf("accepted %+v", req)
		}
	}
}
