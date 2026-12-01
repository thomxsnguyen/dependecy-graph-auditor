package risk

import (
	"context"
	"errors"
	"fmt"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/sourcehttp"
	"math"
	"net/http"
	"net/url"
	"sort"
	"time"

	"github.com/thomxsnguyen/mini-distributed-job-api/internal/scan"
)

type VersionMetadata struct {
	Dependencies map[string]string `json:"dependencies"`
	Deprecated   string            `json:"deprecated"`
}
type History struct {
	Versions map[string]VersionMetadata `json:"versions"`
	Time     map[string]string          `json:"time"`
}
type HistorySource interface {
	History(context.Context, string) (History, error)
}
type NPMHistory struct {
	Client  *http.Client
	BaseURL string
}

func NewNPMHistory() *NPMHistory {
	return &NPMHistory{Client: &http.Client{Timeout: 15 * time.Second}, BaseURL: "https://registry.npmjs.org"}
}
func (n *NPMHistory) History(ctx context.Context, name string) (History, error) {
	var h History
	req, err := http.NewRequestWithContext(ctx, "GET", n.BaseURL+"/"+url.PathEscape(name), nil)
	if err != nil {
		return h, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := sourcehttp.Do(ctx, n.Client, req)
	if err != nil {
		return h, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return h, fmt.Errorf("npm history HTTP %d", resp.StatusCode)
	}
	if err = sourcehttp.DecodeJSON(resp.Body, 16<<20, &h); err != nil {
		return h, err
	}
	if h.Versions == nil || h.Time == nil {
		return h, errors.New("npm history missing versions or publication times")
	}
	return h, nil
}

type Thresholds struct {
	InactiveDays      int     `json:"inactive_days"`
	DependencyDelta   int     `json:"dependency_delta"`
	GrowthFactor      float64 `json:"growth_factor"`
	CadenceFactor     float64 `json:"cadence_factor"`
	BaselineIntervals int     `json:"baseline_intervals"`
}

func DefaultThresholds() Thresholds {
	return Thresholds{InactiveDays: 730, DependencyDelta: 5, GrowthFactor: 2, CadenceFactor: 10, BaselineIntervals: 3}
}

type Evaluation struct {
	Findings    []Finding
	Coverage    map[string]Coverage
	Observation any
}
type Evaluator interface {
	Evaluate(context.Context, scan.Node, time.Time) (Evaluation, error)
}
type Signals struct {
	Source HistorySource
	Rules  Thresholds
}

func (s Signals) Evaluate(ctx context.Context, node scan.Node, now time.Time) (Evaluation, error) {
	result := Evaluation{Findings: []Finding{}, Coverage: map[string]Coverage{}}
	rules := s.Rules
	if rules.InactiveDays <= 0 {
		rules = DefaultThresholds()
	}
	if rules.DependencyDelta <= 0 || rules.GrowthFactor <= 1 || rules.CadenceFactor <= 1 || rules.BaselineIntervals < 2 {
		return result, errors.New("invalid signal thresholds")
	}
	history, err := s.Source.History(ctx, node.Name)
	if err != nil {
		return result, err
	}
	current, ok := history.Versions[node.Version]
	if !ok {
		return result, errors.New("selected version missing from npm history")
	}
	type release struct {
		Version string
		At      time.Time
	}
	releases := []release{}
	for version := range history.Versions {
		raw := history.Time[version]
		at, err := time.Parse(time.RFC3339Nano, raw)
		if err != nil || at.After(now) {
			continue
		}
		releases = append(releases, release{version, at})
	}
	sort.Slice(releases, func(i, j int) bool {
		if releases[i].At.Equal(releases[j].At) {
			return releases[i].Version < releases[j].Version
		}
		return releases[i].At.Before(releases[j].At)
	})
	selected := -1
	for i, r := range releases {
		if r.Version == node.Version {
			selected = i
		}
	}
	// Keep the inputs needed to explain rules rather than retaining every
	// historical manifest for every graph node until the report commits.
	observation := map[string]any{"selected_version": node.Version, "versions_observed": len(history.Versions), "thresholds": rules, "deprecated": current.Deprecated, "dependency_count": len(current.Dependencies)}
	if len(releases) > 0 {
		observation["latest_publication"] = releases[len(releases)-1]
	}
	if selected >= 0 {
		start := selected - rules.BaselineIntervals - 1
		if start < 0 {
			start = 0
		}
		observation["publication_window"] = append([]release{}, releases[start:selected+1]...)
	}
	result.Observation = observation
	for _, dim := range []string{"maintenance", "release_anomalies"} {
		result.Coverage[dim] = Coverage{Expected: 1, Observed: 1, State: "complete", Errors: []string{}}
	}
	if selected < 0 || len(releases) == 0 {
		return result, errors.New("selected version publication timestamp missing or invalid")
	}
	add := func(dim, id, severity, explanation string, evidence any) {
		result.Findings = append(result.Findings, Finding{Package: node.Name, Version: node.Version, Dimension: dim, RuleID: id, RuleVersion: RuleVersion, Severity: severity, Explanation: explanation, Source: "https://registry.npmjs.org/" + url.PathEscape(node.Name), ObservedAt: now, Evidence: evidence})
	}
	if current.Deprecated != "" {
		add("maintenance", "npm-deprecated", "moderate", "This exact version is marked deprecated by its publisher.", map[string]any{"message": current.Deprecated})
	}
	idle := int(now.Sub(releases[len(releases)-1].At).Hours() / 24)
	if idle >= rules.InactiveDays {
		add("maintenance", "release-inactivity", "moderate", "No package release was observed within the configured window. Inactivity alone does not establish abandonment.", map[string]any{"days": idle, "threshold_days": rules.InactiveDays, "latest_publication": releases[len(releases)-1].At})
	}
	if selected < rules.BaselineIntervals+1 {
		result.Coverage["release_anomalies"] = Coverage{Expected: 1, Observed: 0, State: "unknown", Errors: []string{"insufficient preceding publication intervals for cadence baseline"}}
	}
	if len(releases) != len(history.Versions) {
		result.Coverage["release_anomalies"] = Coverage{Expected: 1, Observed: 0, State: "unknown", Errors: []string{"some publication timestamps are missing, invalid or in the future"}}
	}
	if selected > 0 {
		prior := history.Versions[releases[selected-1].Version]
		added, removed := []string{}, []string{}
		for name := range current.Dependencies {
			if _, ok := prior.Dependencies[name]; !ok {
				added = append(added, name)
			}
		}
		for name := range prior.Dependencies {
			if _, ok := current.Dependencies[name]; !ok {
				removed = append(removed, name)
			}
		}
		sort.Strings(added)
		sort.Strings(removed)
		observation["added_dependency_count"] = len(added)
		observation["removed_dependency_count"] = len(removed)
		observation["previous_version"] = releases[selected-1].Version
		observation["previous_dependency_count"] = len(prior.Dependencies)
		if (len(added) >= rules.DependencyDelta && float64(len(current.Dependencies)) >= rules.GrowthFactor*math.Max(1, float64(len(prior.Dependencies)))) || (len(removed) >= rules.DependencyDelta && len(removed)*2 >= len(prior.Dependencies)) {
			add("release_anomalies", "dependency-change", "moderate", "This release changed its direct dependency set beyond the configured threshold. This is a review signal, not evidence of compromise.", map[string]any{"previous_version": releases[selected-1].Version, "added": added, "removed": removed, "thresholds": rules})
		}
	}
	if selected >= rules.BaselineIntervals+1 {
		gaps := []float64{}
		for i := selected - rules.BaselineIntervals; i < selected; i++ {
			gap := releases[i].At.Sub(releases[i-1].At).Seconds()
			if gap > 0 {
				gaps = append(gaps, gap)
			}
		}
		sort.Float64s(gaps)
		gap := releases[selected].At.Sub(releases[selected-1].At).Seconds()
		if len(gaps) == rules.BaselineIntervals && gap < gaps[len(gaps)/2]/rules.CadenceFactor {
			add("release_anomalies", "publishing-cadence", "moderate", "This release followed its predecessor unusually quickly compared with the preceding publication intervals.", map[string]any{"gap_seconds": gap, "median_baseline_seconds": gaps[len(gaps)/2], "factor": rules.CadenceFactor})
		}
	}
	return result, nil
}
