// Package scan implements M1 persistent dependency traversal. Risk evaluation
// and HTTP submission belong to later milestones.
package scan

import (
	"encoding/json"
	"time"

	"github.com/thomxsnguyen/mini-distributed-job-api/internal/auditor"
)

// Request represents either a published package or an explicit local manifest.
type Request struct {
	Name         string
	Version      string
	Local        bool
	Dependencies []Dependency
}

type Dependency struct{ Name, Range, Kind string }

// Payload preserves the incoming relationship until the target resolves. A
// failed target is stored as unresolved, never as an invented exact node.
type Payload struct {
	Name        string
	Version     string
	FromName    string
	FromVersion string
	Kind        string
}

type Status struct {
	ID               string          `json:"id"`
	RootName         string          `json:"package"`
	RequestedVersion string          `json:"version"`
	LocalRoot        bool            `json:"local_root"`
	State            string          `json:"status"`
	Pending          int             `json:"pending"`
	Running          int             `json:"running"`
	Completed        int             `json:"completed"`
	DeadLettered     int             `json:"dead_lettered"`
	Coverage         json.RawMessage `json:"coverage"`
	CreatedAt        time.Time       `json:"created_at"`
	StartedAt        *time.Time      `json:"started_at"`
	FinishedAt       *time.Time      `json:"finished_at"`
}
type Node struct {
	Ecosystem  string                  `json:"ecosystem"`
	Name       string                  `json:"name"`
	Version    string                  `json:"version"`
	Metadata   auditor.PackageMetadata `json:"metadata"`
	ObservedAt time.Time               `json:"observed_at"`
}
type Edge struct {
	FromName      string `json:"from_name"`
	FromVersion   string `json:"from_version"`
	ToName        string `json:"to_name"`
	ToVersion     string `json:"to_version"`
	DeclaredRange string `json:"declared_range"`
	Kind          string `json:"kind"`
}
type Unresolved struct {
	FromName      string `json:"from_name"`
	FromVersion   string `json:"from_version"`
	Name          string `json:"name"`
	DeclaredRange string `json:"declared_range"`
	Kind          string `json:"kind"`
	Reason        string `json:"reason"`
}
type Graph struct {
	Nodes      []Node       `json:"nodes"`
	Edges      []Edge       `json:"edges"`
	Unresolved []Unresolved `json:"unresolved"`
}
