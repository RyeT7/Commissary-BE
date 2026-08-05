package metrics

import (
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"sync"
)

var DefaultBuckets = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60}

type Registry struct {
	mu         sync.Mutex
	counters   map[string]*family
	gauges     map[string]*family
	histograms map[string]*histogramFamily
	order      []string
}

func NewRegistry() *Registry {
	return &Registry{
		counters:   map[string]*family{},
		gauges:     map[string]*family{},
		histograms: map[string]*histogramFamily{},
	}
}

type family struct {
	name    string
	help    string
	labels  []string
	samples map[string]*sample
}

type sample struct {
	values []string
	value  float64
}

type histogramFamily struct {
	name    string
	help    string
	labels  []string
	buckets []float64
	series  map[string]*histogramSeries
}

type histogramSeries struct {
	values []string
	counts []uint64
	sum    float64
	count  uint64
}

func (r *Registry) CounterAdd(name, help string, labels []string, values []string, delta float64) {
	r.mu.Lock()
	defer r.mu.Unlock()

	f, ok := r.counters[name]
	if !ok {
		f = &family{name: name, help: help, labels: labels, samples: map[string]*sample{}}
		r.counters[name] = f
		r.order = append(r.order, "counter:"+name)
	}
	key := joinValues(values)
	s, ok := f.samples[key]
	if !ok {
		s = &sample{values: values}
		f.samples[key] = s
	}
	s.value += delta
}

func (r *Registry) CounterInc(name, help string, labels []string, values []string) {
	r.CounterAdd(name, help, labels, values, 1)
}

func (r *Registry) GaugeSet(name, help string, labels []string, values []string, value float64) {
	r.mu.Lock()
	defer r.mu.Unlock()

	f, ok := r.gauges[name]
	if !ok {
		f = &family{name: name, help: help, labels: labels, samples: map[string]*sample{}}
		r.gauges[name] = f
		r.order = append(r.order, "gauge:"+name)
	}
	key := joinValues(values)
	s, ok := f.samples[key]
	if !ok {
		s = &sample{values: values}
		f.samples[key] = s
	}
	s.value = value
}

func (r *Registry) Observe(name, help string, labels []string, values []string, v float64) {
	r.mu.Lock()
	defer r.mu.Unlock()

	f, ok := r.histograms[name]
	if !ok {
		f = &histogramFamily{
			name:    name,
			help:    help,
			labels:  labels,
			buckets: DefaultBuckets,
			series:  map[string]*histogramSeries{},
		}
		r.histograms[name] = f
		r.order = append(r.order, "histogram:"+name)
	}
	key := joinValues(values)
	s, ok := f.series[key]
	if !ok {
		s = &histogramSeries{values: values, counts: make([]uint64, len(f.buckets))}
		f.series[key] = s
	}
	s.sum += v
	s.count++
	for i, b := range f.buckets {
		if v <= b {
			s.counts[i]++
		}
	}
}

func (r *Registry) WritePrometheus(w io.Writer) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	var buf strings.Builder
	for _, entry := range r.order {
		kind, name, _ := strings.Cut(entry, ":")
		switch kind {
		case "counter":
			writeFamily(&buf, r.counters[name], "counter")
		case "gauge":
			writeFamily(&buf, r.gauges[name], "gauge")
		case "histogram":
			writeHistogram(&buf, r.histograms[name])
		}
	}
	_, err := io.WriteString(w, buf.String())
	return err
}

func writeFamily(buf *strings.Builder, f *family, kind string) {
	if f == nil || len(f.samples) == 0 {
		return
	}
	fmt.Fprintf(buf, "# HELP %s %s\n# TYPE %s %s\n", f.name, f.help, f.name, kind)
	for _, key := range sortedKeys(f.samples) {
		s := f.samples[key]
		fmt.Fprintf(buf, "%s%s %s\n", f.name, formatLabels(f.labels, s.values), formatFloat(s.value))
	}
}

func writeHistogram(buf *strings.Builder, f *histogramFamily) {
	if f == nil || len(f.series) == 0 {
		return
	}
	fmt.Fprintf(buf, "# HELP %s %s\n# TYPE %s histogram\n", f.name, f.help, f.name)
	keys := make([]string, 0, len(f.series))
	for k := range f.series {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	for _, key := range keys {
		s := f.series[key]
		for i, b := range f.buckets {
			labels := append(append([]string{}, f.labels...), "le")
			values := append(append([]string{}, s.values...), formatFloat(b))
			fmt.Fprintf(buf, "%s_bucket%s %d\n", f.name, formatLabels(labels, values), s.counts[i])
		}
		labels := append(append([]string{}, f.labels...), "le")
		values := append(append([]string{}, s.values...), "+Inf")
		fmt.Fprintf(buf, "%s_bucket%s %d\n", f.name, formatLabels(labels, values), s.count)
		fmt.Fprintf(buf, "%s_sum%s %s\n", f.name, formatLabels(f.labels, s.values), formatFloat(s.sum))
		fmt.Fprintf(buf, "%s_count%s %d\n", f.name, formatLabels(f.labels, s.values), s.count)
	}
}

func sortedKeys(m map[string]*sample) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func joinValues(values []string) string {
	return strings.Join(values, "\x00")
}

func formatLabels(names, values []string) string {
	if len(names) == 0 {
		return ""
	}
	parts := make([]string, 0, len(names))
	for i, n := range names {
		v := ""
		if i < len(values) {
			v = values[i]
		}
		parts = append(parts, n+`="`+escapeLabel(v)+`"`)
	}
	return "{" + strings.Join(parts, ",") + "}"
}

func escapeLabel(v string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`)
	return r.Replace(v)
}

func formatFloat(v float64) string {
	return strconv.FormatFloat(v, 'g', -1, 64)
}
