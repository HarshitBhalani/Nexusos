// Package metrics is a small Prometheus text-format registry (standard
// library only). It holds the series the alert rules in
// deploy/monitoring/alerts.yml are written against.
package metrics

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DurationBuckets are the latency histogram bounds in seconds; 0.3 and 0.6
// are the read and write p95 targets.
var DurationBuckets = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.2, 0.3, 0.45, 0.6, 1, 2.5, 5, 10}

// Registry holds counters, histograms and gauges and writes them out.
type Registry struct {
	mu       sync.Mutex
	service  string
	help     map[string]string
	kinds    map[string]string
	counters map[string]map[string]float64 // name -> label set -> value
	hists    map[string]map[string]*histogram
	gauges   map[string]func() float64
}

type histogram struct {
	counts []uint64 // per bucket, not cumulative
	sum    float64
	total  uint64
}

// New returns a registry whose series all carry service="<service>".
func New(service string) *Registry {
	return &Registry{
		service:  service,
		help:     map[string]string{},
		kinds:    map[string]string{},
		counters: map[string]map[string]float64{},
		hists:    map[string]map[string]*histogram{},
		gauges:   map[string]func() float64{},
	}
}

// Default is the process-wide registry.
var Default = New("nexusos")

// SetService names the process on every series of r.
func (r *Registry) SetService(name string) {
	r.mu.Lock()
	r.service = name
	r.mu.Unlock()
}

// Labels is an ordered list of name, value pairs.
type Labels []string

func (l Labels) key() string {
	var b strings.Builder
	for i := 0; i+1 < len(l); i += 2 {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(l[i])
		b.WriteString(`="`)
		b.WriteString(escape(l[i+1]))
		b.WriteByte('"')
	}
	return b.String()
}

func escape(v string) string {
	return strings.NewReplacer(`\`, `\\`, "\n", `\n`, `"`, `\"`).Replace(v)
}

func (r *Registry) declare(name, kind, help string) {
	if _, ok := r.kinds[name]; !ok {
		r.kinds[name] = kind
		r.help[name] = help
	}
}

// Add increases a counter.
func (r *Registry) Add(name, help string, v float64, labels Labels) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.declare(name, "counter", help)
	m := r.counters[name]
	if m == nil {
		m = map[string]float64{}
		r.counters[name] = m
	}
	m[labels.key()] += v
}

// Observe records one value in a histogram with DurationBuckets.
func (r *Registry) Observe(name, help string, v float64, labels Labels) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.declare(name, "histogram", help)
	m := r.hists[name]
	if m == nil {
		m = map[string]*histogram{}
		r.hists[name] = m
	}
	k := labels.key()
	h := m[k]
	if h == nil {
		h = &histogram{counts: make([]uint64, len(DurationBuckets))}
		m[k] = h
	}
	for i, ub := range DurationBuckets {
		if v <= ub {
			h.counts[i]++
			break
		}
	}
	h.sum += v
	h.total++
}

// Gauge registers a value read at scrape time.
func (r *Registry) Gauge(name, help string, fn func() float64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.declare(name, "gauge", help)
	r.gauges[name] = fn
}

func (r *Registry) series(base, labels string) string {
	svc := `service="` + escape(r.service) + `"`
	if labels == "" {
		return base + "{" + svc + "}"
	}
	return base + "{" + svc + "," + labels + "}"
}

func num(v float64) string {
	if math.IsInf(v, 1) {
		return "+Inf"
	}
	return strconv.FormatFloat(v, 'g', -1, 64)
}

// Write prints every series in the Prometheus text format, sorted.
func (r *Registry) Write(w io.Writer) error {
	r.mu.Lock()
	gauges := make(map[string]func() float64, len(r.gauges))
	for k, v := range r.gauges {
		gauges[k] = v
	}
	r.mu.Unlock()
	values := map[string]float64{}
	for name, fn := range gauges {
		values[name] = fn() // outside the lock: may query pools
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	names := make([]string, 0, len(r.kinds))
	for n := range r.kinds {
		names = append(names, n)
	}
	sort.Strings(names)
	var b strings.Builder
	for _, name := range names {
		fmt.Fprintf(&b, "# HELP %s %s\n# TYPE %s %s\n", name, r.help[name], name, r.kinds[name])
		switch r.kinds[name] {
		case "counter":
			for _, k := range sortedKeys(r.counters[name]) {
				fmt.Fprintf(&b, "%s %s\n", r.series(name, k), num(r.counters[name][k]))
			}
		case "gauge":
			if v, ok := values[name]; ok {
				fmt.Fprintf(&b, "%s %s\n", r.series(name, ""), num(v))
			}
		case "histogram":
			for _, k := range sortedKeys(r.hists[name]) {
				h := r.hists[name][k]
				var cum uint64
				for i, ub := range DurationBuckets {
					cum += h.counts[i]
					fmt.Fprintf(&b, "%s %d\n", r.series(name+"_bucket", joinLabels(k, `le="`+num(ub)+`"`)), cum)
				}
				fmt.Fprintf(&b, "%s %d\n", r.series(name+"_bucket", joinLabels(k, `le="+Inf"`)), h.total)
				fmt.Fprintf(&b, "%s %s\n", r.series(name+"_sum", k), num(h.sum))
				fmt.Fprintf(&b, "%s %d\n", r.series(name+"_count", k), h.total)
			}
		}
	}
	_, err := io.WriteString(w, b.String())
	return err
}

func joinLabels(a, b string) string {
	if a == "" {
		return b
	}
	return a + "," + b
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Handler serves the registry at a scrape endpoint.
func (r *Registry) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		_ = r.Write(w)
	})
}

// ObserveHTTP records one served request.
func ObserveHTTP(method, route string, status int, d time.Duration) {
	code := strconv.Itoa(status)
	Default.Add("http_requests_total", "HTTP requests served.", 1,
		Labels{"method", method, "route", route, "status", code})
	Default.Observe("http_request_duration_seconds", "HTTP request latency.", d.Seconds(),
		Labels{"method", method})
}

// RefreshReuse counts a replayed refresh token (possible session theft).
func RefreshReuse() {
	Default.Add("nexusos_auth_refresh_reuse_total", "Refresh tokens replayed after rotation.", 1, nil)
}

// JobFailed counts a background task that returned an error.
func JobFailed(taskType string) {
	Default.Add("nexusos_jobs_failed_total", "Background tasks that failed.", 1, Labels{"type", taskType})
}

// PoolStats is the part of a pgx pool's statistics the alerts use.
type PoolStats interface {
	AcquiredConns() int32
	MaxConns() int32
}

// RegisterPool exposes connection-pool saturation of the process's pool.
func RegisterPool(stat func() PoolStats) {
	Default.Gauge("nexusos_db_pool_acquired_conns", "Postgres connections in use.",
		func() float64 { return float64(stat().AcquiredConns()) })
	Default.Gauge("nexusos_db_pool_max_conns", "Postgres pool size.",
		func() float64 { return float64(stat().MaxConns()) })
}

// Serve exposes the registry at /metrics on addr until ctx ends. Keep addr
// off the public listener: it is for the Prometheus scraper only.
func Serve(ctx context.Context, addr string, log *slog.Logger) {
	if addr == "" {
		return
	}
	mux := http.NewServeMux()
	mux.Handle("GET /metrics", Default.Handler())
	srv := &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(sctx)
	}()
	go func() {
		log.Info("metrics listening", "addr", addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("metrics server stopped", "error", err)
		}
	}()
}
