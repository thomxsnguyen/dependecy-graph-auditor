// Package publicdemo constrains anonymous use without requiring user accounts.
package publicdemo

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

type Policy struct {
	DB                *pgxpool.Pool
	RequestsPerMinute int
	MaxActive         int
	TrustProxy        bool
	RequireWorkers    bool
	mu                sync.Mutex
	clients           map[string]bucket
	now               func() time.Time
}
type bucket struct {
	Start time.Time
	Count int
}

func New(db *pgxpool.Pool, perMinute, maxActive int, trustProxy bool) *Policy {
	return &Policy{DB: db, RequestsPerMinute: perMinute, MaxActive: maxActive, TrustProxy: trustProxy, clients: map[string]bucket{}, now: time.Now}
}
func reject(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": code, "message": message}})
}
func (p *Policy) Wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" || r.Method == "HEAD" {
			next.ServeHTTP(w, r)
			return
		}
		allowed := r.Method == "POST" && (r.URL.Path == "/scans" || r.URL.Path == "/api/jobs")
		if !allowed {
			reject(w, 403, "operator_only", "This action is not available on the public demo.")
			return
		}
		host, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil {
			host = r.RemoteAddr
		}
		if p.TrustProxy {
			if ip := net.ParseIP(r.Header.Get("X-Real-IP")); ip != nil {
				host = ip.String()
			}
		}
		if !p.allow(host) {
			w.Header().Set("Retry-After", "60")
			reject(w, 429, "rate_limited", "Too many submissions. Please wait a minute before trying again.")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		// A short session lock serializes admission across API replicas. Holding the
		// lock through the handler makes the count and accepted insertion atomic.
		conn, err := p.DB.Acquire(ctx)
		if err != nil {
			reject(w, 503, "unavailable", "The service is temporarily unavailable. Please retry shortly.")
			return
		}
		defer conn.Release()
		var admitted bool
		if err = conn.QueryRow(ctx, `SELECT pg_try_advisory_lock(713024189)`).Scan(&admitted); err != nil || !admitted {
			w.Header().Set("Retry-After", "1")
			reject(w, 429, "busy", "Another submission is being accepted. Please retry shortly.")
			return
		}
		defer func() {
			cleanup, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			if _, err := conn.Exec(cleanup, `SELECT pg_advisory_unlock(713024189)`); err != nil {
				_ = conn.Conn().Close(cleanup)
			}
		}()
		if p.RequireWorkers {
			var workers int
			if err = conn.QueryRow(ctx, `SELECT count(*) FROM workers WHERE heartbeat_at>clock_timestamp()-interval '30 seconds'`).Scan(&workers); err != nil || workers == 0 {
				reject(w, 503, "workers_unavailable", "Workers are recovering. Please retry shortly; previously accepted work is preserved.")
				return
			}
		}
		var active int
		err = conn.QueryRow(ctx, `SELECT (SELECT count(*) FROM scans s WHERE NOT EXISTS(SELECT 1 FROM risk_reports WHERE scan_id=s.id))+(SELECT count(*) FROM jobs WHERE internal=false AND type<>'scan_package' AND status IN ('pending','running','waiting','retry_scheduled'))`).Scan(&active)
		if err != nil {
			reject(w, 503, "unavailable", "The service is temporarily unavailable. Please retry shortly.")
			return
		}
		if active >= p.MaxActive {
			w.Header().Set("Retry-After", "15")
			reject(w, 429, "queue_full", "The analysis queue is full. Please try again shortly.")
			return
		}
		next.ServeHTTP(w, r)
	})
}
func (p *Policy) allow(client string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now()
	// Expire inactive clients on submissions; retain at most 10000 buckets.
	if len(p.clients) >= 10000 {
		for key, b := range p.clients {
			if now.Sub(b.Start) >= time.Minute {
				delete(p.clients, key)
			}
		}
		if len(p.clients) >= 10000 {
			return false
		}
	}
	client = strings.TrimSpace(client)
	b := p.clients[client]
	if now.Sub(b.Start) >= time.Minute {
		b = bucket{Start: now}
	}
	if b.Count >= p.RequestsPerMinute {
		return false
	}
	b.Count++
	p.clients[client] = b
	return true
}
