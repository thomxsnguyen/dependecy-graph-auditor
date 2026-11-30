package risk

import (
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/scan"
	"sort"
)

func key(name, version string) string { return name + "@" + version }

// GraphMetrics computes a cycle-safe BFS and Kahn cycle detection over unique
// edges. Only reachable npm versions contribute to package counts.
func GraphMetrics(g scan.Graph, s scan.Status) (Complexity, map[string][]string) {
	root := key(s.RootName, s.RequestedVersion)
	if s.LocalRoot {
		root = key(s.RootName, "")
	}
	adj := map[string]map[string]bool{}
	in := map[string]int{}
	for _, n := range g.Nodes {
		in[key(n.Name, n.Version)] = 0
	}
	for _, e := range g.Edges {
		a, b := key(e.FromName, e.FromVersion), key(e.ToName, e.ToVersion)
		if adj[a] == nil {
			adj[a] = map[string]bool{}
		}
		if !adj[a][b] {
			adj[a][b] = true
			in[b]++
		}
	}
	paths := map[string][]string{root: {root}}
	queue := []string{root}
	depth := 0
	for len(queue) > 0 {
		a := queue[0]
		queue = queue[1:]
		children := []string{}
		for b := range adj[a] {
			children = append(children, b)
		}
		sort.Strings(children)
		for _, b := range children {
			if _, seen := paths[b]; !seen {
				p := append([]string{}, paths[a]...)
				paths[b] = append(p, b)
				queue = append(queue, b)
				if len(paths[b])-1 > depth {
					depth = len(paths[b]) - 1
				}
			}
		}
	}
	m := Complexity{Depth: depth}
	for _, n := range g.Nodes {
		if _, ok := paths[key(n.Name, n.Version)]; ok && n.Ecosystem == "npm" {
			m.UniquePackages++
		}
	}
	for a, children := range adj {
		if _, ok := paths[a]; ok && len(children) > m.MaxFanOut {
			m.MaxFanOut = len(children)
		}
	}
	degrees := map[string]int{}
	for a := range paths {
		degrees[a] = 0
	}
	for a, children := range adj {
		if _, ok := paths[a]; !ok {
			continue
		}
		for b := range children {
			degrees[b]++
		}
	}
	for _, v := range degrees {
		if v > 1 {
			m.SharedDependencies++
		}
	}
	queue = nil
	for a, d := range degrees {
		if d == 0 {
			queue = append(queue, a)
		}
	}
	removed := 0
	for len(queue) > 0 {
		a := queue[0]
		queue = queue[1:]
		removed++
		for b := range adj[a] {
			degrees[b]--
			if degrees[b] == 0 {
				queue = append(queue, b)
			}
		}
	}
	m.Cyclic = removed < len(degrees)
	return m, paths
}
