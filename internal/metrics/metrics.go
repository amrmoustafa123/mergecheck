// Package metrics is a tiny dependency-free Prometheus text-format exporter
// (counters, histograms and gauge functions with labels).
package metrics

import (
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
)

type Registry struct {
	mu    sync.Mutex
	order []writer
}

type writer interface{ write(w io.Writer) }

func New() *Registry { return &Registry{} }

func (r *Registry) add(w writer) {
	r.mu.Lock()
	r.order = append(r.order, w)
	r.mu.Unlock()
}

// labelKey renders k,v pairs as `k="v",k2="v2"` (sorted by key, values escaped).
func labelKey(kv []string) string {
	if len(kv)%2 != 0 {
		kv = append(kv, "")
	}
	pairs := make([]string, 0, len(kv)/2)
	for i := 0; i < len(kv); i += 2 {
		v := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(kv[i+1])
		pairs = append(pairs, fmt.Sprintf(`%s="%s"`, kv[i], v))
	}
	sort.Strings(pairs)
	return strings.Join(pairs, ",")
}

func braces(l string) string {
	if l == "" {
		return ""
	}
	return "{" + l + "}"
}

// ---- counter ----

type Counter struct {
	name, help string
	mu         sync.Mutex
	vals       map[string]float64
}

func (r *Registry) Counter(name, help string) *Counter {
	c := &Counter{name: name, help: help, vals: map[string]float64{}}
	r.add(c)
	return c
}

func (c *Counter) Inc(labels ...string) { c.Add(1, labels...) }

func (c *Counter) Add(v float64, labels ...string) {
	c.mu.Lock()
	c.vals[labelKey(labels)] += v
	c.mu.Unlock()
}

func (c *Counter) write(w io.Writer) {
	c.mu.Lock()
	defer c.mu.Unlock()
	fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s counter\n", c.name, c.help, c.name)
	for _, k := range sortedKeys(c.vals) {
		fmt.Fprintf(w, "%s%s %g\n", c.name, braces(k), c.vals[k])
	}
}

// ---- histogram ----

type series struct {
	counts []uint64
	sum    float64
	n      uint64
}

type Histogram struct {
	name, help string
	buckets    []float64
	mu         sync.Mutex
	data       map[string]*series
}

func (r *Registry) Histogram(name, help string, buckets []float64) *Histogram {
	h := &Histogram{name: name, help: help, buckets: buckets, data: map[string]*series{}}
	r.add(h)
	return h
}

func (h *Histogram) Observe(v float64, labels ...string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	k := labelKey(labels)
	s := h.data[k]
	if s == nil {
		s = &series{counts: make([]uint64, len(h.buckets))}
		h.data[k] = s
	}
	for i, b := range h.buckets {
		if v <= b {
			s.counts[i]++
		}
	}
	s.sum += v
	s.n++
}

func (h *Histogram) write(w io.Writer) {
	h.mu.Lock()
	defer h.mu.Unlock()
	fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s histogram\n", h.name, h.help, h.name)
	keys := make([]string, 0, len(h.data))
	for k := range h.data {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		s, sep := h.data[k], ""
		if k != "" {
			sep = ","
		}
		for i, b := range h.buckets {
			fmt.Fprintf(w, "%s_bucket{%s%sle=\"%g\"} %d\n", h.name, k, sep, b, s.counts[i])
		}
		fmt.Fprintf(w, "%s_bucket{%s%sle=\"+Inf\"} %d\n", h.name, k, sep, s.n)
		fmt.Fprintf(w, "%s_sum%s %g\n%s_count%s %d\n", h.name, braces(k), s.sum, h.name, braces(k), s.n)
	}
}

// ---- gauge function ----

type gaugeFn struct {
	name, help string
	fn         func() float64
}

// GaugeFunc registers a gauge whose value is read at scrape time.
func (r *Registry) GaugeFunc(name, help string, fn func() float64) {
	r.add(&gaugeFn{name, help, fn})
}

func (g *gaugeFn) write(w io.Writer) {
	fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s gauge\n%s %g\n", g.name, g.help, g.name, g.name, g.fn())
}

func sortedKeys(m map[string]float64) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// Handler serves the registry in the Prometheus text format.
func (r *Registry) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4")
		r.mu.Lock()
		ws := append([]writer(nil), r.order...)
		r.mu.Unlock()
		for _, x := range ws {
			x.write(w)
		}
	})
}
