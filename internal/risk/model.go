// Package risk evaluates observed evidence, never guarantees package safety.
package risk

import (
	"context"
	"encoding/json"
	"time"
)

const RuleVersion = "heuristic-v1"

type Finding struct {
	Package     string    `json:"package"`
	Version     string    `json:"version"`
	Dimension   string    `json:"dimension"`
	RuleID      string    `json:"rule_id"`
	RuleVersion string    `json:"rule_version"`
	Severity    string    `json:"severity"`
	Explanation string    `json:"explanation"`
	Source      string    `json:"source"`
	ObservedAt  time.Time `json:"observed_at"`
	Evidence    any       `json:"evidence"`
	Path        []string  `json:"path"`
	Direct      bool      `json:"direct"`
}
type Coverage struct {
	Expected int      `json:"expected"`
	Observed int      `json:"observed"`
	State    string   `json:"state"`
	Errors   []string `json:"errors"`
}
type Complexity struct {
	UniquePackages     int  `json:"unique_packages"`
	Depth              int  `json:"depth"` // maximum shortest-path distance from the root
	MaxFanOut          int  `json:"max_fan_out"`
	SharedDependencies int  `json:"shared_dependencies"`
	Cyclic             bool `json:"cyclic"`
}
type Report struct {
	Package               string              `json:"package"`
	Version               string              `json:"version"`
	FinishedAt            time.Time           `json:"finished_at"`
	DirectDependencyCount int                 `json:"direct_dependency_count"`
	Dataset               string              `json:"dataset"`
	ScanID                string              `json:"scan_id"`
	Status                string              `json:"status"`
	ObservedAt            time.Time           `json:"observed_at"`
	ScoringVersion        string              `json:"scoring_version"`
	Findings              []Finding           `json:"findings"`
	Coverage              map[string]Coverage `json:"coverage"`
	Complexity            Complexity          `json:"complexity"`
	DirectScores          map[string]float64  `json:"direct_scores"`
	ExposureScores        map[string]float64  `json:"exposure_scores"`
	Aggregate             *float64            `json:"aggregate"`
	Category              string              `json:"category,omitempty"`
	// Sources retain raw observations even when no rule produces a finding.
	Sources map[string]json.RawMessage `json:"sources"`
}
type Advisory struct {
	ID        string `json:"id"`
	Summary   string `json:"summary"`
	Withdrawn string `json:"withdrawn,omitempty"`
	Severity  []struct {
		Type  string `json:"type"`
		Score string `json:"score"`
	} `json:"severity"`
	DatabaseSpecific struct {
		Severity string `json:"severity"`
	} `json:"database_specific"`
}
type AdvisorySource interface {
	Query(context.Context, string, string) ([]Advisory, error)
}
