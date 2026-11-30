package risk

import (
	"context"
	"errors"
	"fmt"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/scan"
	"testing"
	"time"
)

type historyFixture struct {
	data History
	err  error
}

func (f historyFixture) History(context.Context, string) (History, error) { return f.data, f.err }
func TestTimestampedSyntheticAnomaliesAndMissingHistory(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	h := History{Versions: map[string]VersionMetadata{}, Time: map[string]string{}}
	for i := 0; i < 5; i++ {
		v := fmt.Sprintf("1.0.%d", i)
		h.Versions[v] = VersionMetadata{Dependencies: map[string]string{"old": "1"}}
		h.Time[v] = now.Add(time.Duration(-100+i*20) * 24 * time.Hour).Format(time.RFC3339)
	}
	h.Time["1.0.4"] = now.Add(-time.Hour).Format(time.RFC3339)
	// Move predecessor near target while baseline remains twenty days.
	h.Time["1.0.3"] = now.Add(-2 * time.Hour).Format(time.RFC3339)
	deps := map[string]string{}
	for i := 0; i < 7; i++ {
		deps[fmt.Sprint(i)] = "1"
	}
	h.Versions["1.0.4"] = VersionMetadata{Dependencies: deps, Deprecated: "synthetic fixture"}
	signals := Signals{Source: historyFixture{data: h}, Rules: DefaultThresholds()}
	result, err := signals.Evaluate(context.Background(), scan.Node{Name: "p", Version: "1.0.4"}, now)
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	for _, f := range result.Findings {
		found[f.RuleID] = true
		if !f.ObservedAt.Equal(now) || f.RuleVersion == "" || f.Evidence == nil {
			t.Fatal(f)
		}
	}
	if !found["dependency-change"] || !found["publishing-cadence"] || !found["npm-deprecated"] {
		t.Fatal(found)
	}
	delete(h.Time, "1.0.4")
	if _, err = signals.Evaluate(context.Background(), scan.Node{Name: "p", Version: "1.0.4"}, now); err == nil {
		t.Fatal("missing timestamp treated as complete")
	}
	signals.Source = historyFixture{err: errors.New("outage")}
	if _, err = signals.Evaluate(context.Background(), scan.Node{Name: "p", Version: "1.0.4"}, now); err == nil {
		t.Fatal("outage covered")
	}
}
func TestStableInactivityAndCoverageGatedScores(t *testing.T) {
	now := time.Now().UTC()
	h := History{Versions: map[string]VersionMetadata{"1.0.0": {}}, Time: map[string]string{"1.0.0": now.Add(-800 * 24 * time.Hour).Format(time.RFC3339)}}
	result, err := (Signals{Source: historyFixture{data: h}, Rules: DefaultThresholds()}).Evaluate(context.Background(), scan.Node{Name: "p", Version: "1.0.0"}, now)
	if err != nil || len(result.Findings) != 1 || result.Findings[0].RuleID != "release-inactivity" {
		t.Fatalf("%+v %v", result, err)
	}
	r := Report{Status: "completed", Coverage: map[string]Coverage{}, DirectScores: map[string]float64{}, ExposureScores: map[string]float64{}, Findings: []Finding{{Dimension: "vulnerabilities", Severity: "critical", Direct: false}}}
	for _, d := range []string{"maintenance", "release_anomalies", "vulnerabilities", "complexity"} {
		r.Coverage[d] = Coverage{State: "complete"}
	}
	ProvisionalScores(&r)
	if r.Aggregate == nil || r.ExposureScores["vulnerabilities"] != 100 || r.DirectScores["vulnerabilities"] != 0 {
		t.Fatal(r)
	}
	r.Coverage["maintenance"] = Coverage{State: "unknown"}
	ProvisionalScores(&r)
	if r.Aggregate != nil || r.Category != "" || r.Status != "partial" {
		t.Fatal(r)
	}
}
