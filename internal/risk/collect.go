package risk

import (
	"context"
	"errors"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/scan"
	"sync"
	"time"
)

type observation struct {
	advisories    []Advisory
	advisoryError error
	signals       Evaluation
	signalError   error
}

// collect bounds external-source work and gives every package an explicit result,
// including packages left unknown when the analysis budget expires.
func (s *Service) collect(ctx context.Context, nodes []scan.Node, now time.Time) map[string]observation {
	parallel := s.Concurrency
	if parallel <= 0 {
		parallel = 4
	}
	if parallel > 16 {
		parallel = 16
	}
	timeout := s.Timeout
	if timeout <= 0 {
		timeout = 2 * time.Minute
	}
	sourceCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	results := make([]observation, len(nodes))
	next := make(chan int)
	var wg sync.WaitGroup
	for worker := 0; worker < parallel; worker++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				n := nodes[i]
				if n.Ecosystem != "npm" {
					continue
				}
				o := observation{}
				if err := sourceCtx.Err(); err != nil {
					o.advisoryError = err
					o.signalError = err
					results[i] = o
					continue
				}
				if s.Advisories == nil {
					o.advisoryError = errors.New("advisory source not configured")
				} else {
					o.advisories, o.advisoryError = s.Advisories.Query(sourceCtx, n.Name, n.Version)
				}
				if s.Signals == nil {
					o.signalError = errors.New("npm history evaluator not configured")
				} else {
					o.signals, o.signalError = s.Signals.Evaluate(sourceCtx, n, now)
				}
				results[i] = o
			}
		}()
	}
	for i := range nodes {
		next <- i
	}
	close(next)
	wg.Wait()
	out := map[string]observation{}
	for i, n := range nodes {
		out[key(n.Name, n.Version)] = results[i]
	}
	return out
}
