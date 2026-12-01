// Package sourcehttp retries transient external-source failures within context.
package sourcehttp

import (
	"context"
	"net/http"
	"strconv"
	"time"
)

func Do(ctx context.Context, client *http.Client, request *http.Request) (*http.Response, error) {
	var response *http.Response
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		next := request.Clone(ctx)
		if attempt > 0 && request.Body != nil {
			if request.GetBody == nil {
				return response, err
			}
			next.Body, err = request.GetBody()
			if err != nil {
				return nil, err
			}
		}
		response, err = client.Do(next)
		transient := err != nil || (response != nil && (response.StatusCode == 429 || response.StatusCode >= 500))
		if !transient || attempt == 2 || ctx.Err() != nil || (request.Body != nil && request.GetBody == nil) {
			return response, err
		}
		delay := time.Duration(attempt+1) * 200 * time.Millisecond
		if response != nil {
			if n, e := strconv.ParseInt(response.Header.Get("Retry-After"), 10, 32); e == nil && n > 0 {
				delay = time.Duration(n) * time.Second
			} else if at, e := http.ParseTime(response.Header.Get("Retry-After")); e == nil && time.Until(at) > 0 {
				delay = time.Until(at)
			}
			// A long quota wait becomes explicit unknown coverage rather than tying up
			// a public scan worker. Crawl jobs retain the header for durable scheduling.
			if delay > 5*time.Second {
				return response, err
			}
			response.Body.Close()
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
	return response, err
}
