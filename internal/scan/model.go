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
	ID               string
	RootName         string
	RequestedVersion string
	LocalRoot        bool
	State            string
	Pending          int
	Running          int
	Completed        int
	DeadLettered     int
	Coverage         json.RawMessage
	CreatedAt        time.Time
	StartedAt        *time.Time
	FinishedAt       *time.Time
}

type Node struct {
	Ecosystem  string
	Name       string
	Version    string
	Metadata   auditor.PackageMetadata
	ObservedAt time.Time
}
type Edge struct {
	FromName, FromVersion, ToName, ToVersion, DeclaredRange, Kind string
}
type Unresolved struct {
	FromName, FromVersion, Name, DeclaredRange, Kind, Reason string
}
type Graph struct {
	Nodes      []Node
	Edges      []Edge
	Unresolved []Unresolved
}
