package metrics

import (
	"strings"
	"testing"
)

func render(t *testing.T, r *Registry) string {
	t.Helper()
	var sb strings.Builder
	if err := r.WritePrometheus(&sb); err != nil {
		t.Fatalf("write: %v", err)
	}
	return sb.String()
}

func TestCounterAccumulatesPerLabelSet(t *testing.T) {
	r := NewRegistry()
	r.CounterInc("requests_total", "Requests.", []string{"route"}, []string{"/v1/videos"})
	r.CounterInc("requests_total", "Requests.", []string{"route"}, []string{"/v1/videos"})
	r.CounterInc("requests_total", "Requests.", []string{"route"}, []string{"/healthz"})

	out := render(t, r)
	if !strings.Contains(out, `requests_total{route="/v1/videos"} 2`) {
		t.Errorf("missing accumulated counter in:\n%s", out)
	}
	if !strings.Contains(out, `requests_total{route="/healthz"} 1`) {
		t.Errorf("missing second label set in:\n%s", out)
	}
	if !strings.Contains(out, "# TYPE requests_total counter") {
		t.Error("output is missing the TYPE line")
	}
}

func TestGaugeReplacesRatherThanAccumulates(t *testing.T) {
	r := NewRegistry()
	r.GaugeSet("queue_depth", "Depth.", []string{"kind"}, []string{"transcode"}, 5)
	r.GaugeSet("queue_depth", "Depth.", []string{"kind"}, []string{"transcode"}, 2)

	out := render(t, r)
	if !strings.Contains(out, `queue_depth{kind="transcode"} 2`) {
		t.Errorf("gauge should hold the latest value, got:\n%s", out)
	}
}

func TestHistogramBucketsAreCumulative(t *testing.T) {
	r := NewRegistry()
	for _, v := range []float64{0.001, 0.02, 0.3, 7} {
		r.Observe("latency_seconds", "Latency.", nil, nil, v)
	}

	out := render(t, r)
	for _, want := range []string{
		`latency_seconds_bucket{le="0.005"} 1`,
		`latency_seconds_bucket{le="0.05"} 2`,
		`latency_seconds_bucket{le="0.5"} 3`,
		`latency_seconds_bucket{le="+Inf"} 4`,
		"latency_seconds_count 4",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

func TestLabelValuesAreEscaped(t *testing.T) {
	r := NewRegistry()
	r.CounterInc("weird_total", "Weird.", []string{"path"}, []string{`a"b\c` + "\n"})

	out := render(t, r)
	if !strings.Contains(out, `path="a\"b\\c\n"`) {
		t.Errorf("label value was not escaped, got:\n%s", out)
	}
}

func TestEmptyRegistryRendersNothing(t *testing.T) {
	if out := render(t, NewRegistry()); out != "" {
		t.Errorf("empty registry rendered %q, want empty", out)
	}
}
