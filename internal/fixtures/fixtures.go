// Package fixtures contains synthetic, reproducible data, never live findings.
package fixtures

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/thomxsnguyen/mini-distributed-job-api/internal/auditor"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/risk"
)

const Dataset = "synthetic-fixture-v1"

type Registry struct{ Delay time.Duration }

func (r Registry) FetchPackage(ctx context.Context, name, version string) (*auditor.PackageMetadata, error) {
	timer := time.NewTimer(r.Delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-timer.C:
	}
	deps := map[string]string{}
	switch {
	case name == "fixture-root":
		for i := 0; i < 64; i++ {
			deps[fmt.Sprintf("fixture-branch-%02d", i)] = "1.0.0"
		}
	case strings.HasPrefix(name, "fixture-branch-"):
		var i int
		if _, err := fmt.Sscanf(name, "fixture-branch-%02d", &i); err != nil || i < 0 || i >= 64 {
			return nil, fmt.Errorf("unknown synthetic package")
		}
		deps[fmt.Sprintf("fixture-shared-%02d", i%16)] = "1.0.0"
		deps[fmt.Sprintf("fixture-shared-%02d", (i+1)%16)] = "1.0.0"
	case strings.HasPrefix(name, "fixture-shared-"):
	case name == "fixture-alternative":
		deps["fixture-shared-00"] = "1.0.0"
	default:
		return nil, fmt.Errorf("synthetic mode only supports fixture-root, fixture-alternative and their fixture dependencies")
	}
	if version != "1.0.0" && version != "1.1.0" {
		return nil, fmt.Errorf("synthetic fixtures support only 1.0.0 and 1.1.0")
	}
	return &auditor.PackageMetadata{Name: name, Version: version, License: "MIT", Dependencies: deps, Dataset: Dataset}, nil
}

type Advisories struct{ Revision int }

func (a Advisories) Query(ctx context.Context, name, version string) ([]risk.Advisory, error) {
	if !strings.HasPrefix(name, "fixture-") {
		return nil, fmt.Errorf("synthetic sources cannot evaluate real packages")
	}
	out := []risk.Advisory{}
	if name == "fixture-shared-00" {
		v := risk.Advisory{ID: "SYNTHETIC-ADVISORY-001", Summary: "Synthetic advisory for demonstration; does not describe a real package"}
		v.DatabaseSpecific.Severity = "HIGH"
		if a.Revision > 0 {
			v.DatabaseSpecific.Severity = "CRITICAL"
		}
		out = append(out, v)
	}
	return out, nil
}

type History struct{ Revision int }

func (h History) History(ctx context.Context, name string) (risk.History, error) {
	if !strings.HasPrefix(name, "fixture-") {
		return risk.History{}, fmt.Errorf("synthetic sources cannot evaluate real packages")
	}
	versions := map[string]risk.VersionMetadata{}
	times := map[string]string{}
	for i := 0; i < 5; i++ {
		version := fmt.Sprintf("0.%d.0", i)
		versions[version] = risk.VersionMetadata{Dependencies: map[string]string{"fixture-shared-00": "1.0.0"}}
		times[version] = time.Date(2026, time.Month(7+i), 1, 0, 0, 0, 0, time.UTC).Format(time.RFC3339)
	}
	for _, v := range []string{"1.0.0", "1.1.0"} {
		meta, _ := (Registry{}).FetchPackage(ctx, name, v)
		deps := map[string]string{}
		if meta != nil {
			deps = meta.Dependencies
		}
		deprecated := ""
		if h.Revision > 0 && name == "fixture-root" {
			deprecated = "Synthetic publisher deprecation fixture"
		}
		versions[v] = risk.VersionMetadata{Dependencies: deps, Deprecated: deprecated}
		times[v] = "2026-11-02T00:00:00Z"
	}
	return risk.History{Versions: versions, Time: times}, nil
}
