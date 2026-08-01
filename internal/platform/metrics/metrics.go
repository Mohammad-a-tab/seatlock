// Package metrics provides a minimal counter/gauge registry that exposes
// metrics in Prometheus text exposition format over HTTP.
//
// Deliberately hand-rolled instead of importing the official
// prometheus/client_golang library: the format is simple enough to
// implement correctly in ~80 lines, and doing so keeps this project's
// module dependency graph at zero third-party packages through phase 5,
// which matters in an environment where `go mod tidy` can't reach the
// network. Swapping this for the real client library later is a
// contained change (this package's public API -- Counter/Gauge/Registry
// -- mirrors the shape you'd want anyway).
package metrics

import (
	"fmt"
	"net/http"
	"sort"
	"sync"
)

// Counter is a monotonically-increasing metric (e.g. total requests
// handled, total seats expired).
type Counter struct {
	mu    sync.Mutex
	value float64
}

// Inc increments the counter by 1.
func (c *Counter) Inc() { c.Add(1) }

// Add increments the counter by delta (must be >= 0).
func (c *Counter) Add(delta float64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.value += delta
}

func (c *Counter) get() float64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.value
}

// Gauge is a metric that can go up or down (e.g. current waiting-room
// occupancy, seats currently locked).
type Gauge struct {
	mu    sync.Mutex
	value float64
}

// Set sets the gauge to an absolute value.
func (g *Gauge) Set(v float64) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.value = v
}

// Inc increments the gauge by 1.
func (g *Gauge) Inc() { g.Add(1) }

// Dec decrements the gauge by 1.
func (g *Gauge) Dec() { g.Add(-1) }

// Add adds delta (positive or negative) to the gauge.
func (g *Gauge) Add(delta float64) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.value += delta
}

func (g *Gauge) get() float64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.value
}

type metric struct {
	help    string
	kind    string // "counter" or "gauge"
	counter *Counter
	gauge   *Gauge
}

// Registry holds every metric registered by the application and knows how
// to render them in Prometheus text exposition format.
type Registry struct {
	mu      sync.Mutex
	metrics map[string]*metric
}

// NewRegistry creates an empty registry.
func NewRegistry() *Registry {
	return &Registry{metrics: make(map[string]*metric)}
}

// Counter registers (or returns the existing) counter with the given name.
func (r *Registry) Counter(name, help string) *Counter {
	r.mu.Lock()
	defer r.mu.Unlock()

	if m, ok := r.metrics[name]; ok {
		return m.counter
	}
	c := &Counter{}
	r.metrics[name] = &metric{help: help, kind: "counter", counter: c}
	return c
}

// Gauge registers (or returns the existing) gauge with the given name.
func (r *Registry) Gauge(name, help string) *Gauge {
	r.mu.Lock()
	defer r.mu.Unlock()

	if m, ok := r.metrics[name]; ok {
		return m.gauge
	}
	g := &Gauge{}
	r.metrics[name] = &metric{help: help, kind: "gauge", gauge: g}
	return g
}

// Handler returns an http.Handler serving all registered metrics in
// Prometheus text exposition format at whatever path it's mounted on
// (conventionally /metrics).
func (r *Registry) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.mu.Lock()
		names := make([]string, 0, len(r.metrics))
		for name := range r.metrics {
			names = append(names, name)
		}
		sort.Strings(names) // deterministic output

		w.Header().Set("Content-Type", "text/plain; version=0.0.4")
		for _, name := range names {
			m := r.metrics[name]
			fmt.Fprintf(w, "# HELP %s %s\n", name, m.help)
			fmt.Fprintf(w, "# TYPE %s %s\n", name, m.kind)
			var value float64
			if m.kind == "counter" {
				value = m.counter.get()
			} else {
				value = m.gauge.get()
			}
			fmt.Fprintf(w, "%s %g\n", name, value)
		}
		r.mu.Unlock()
	})
}
