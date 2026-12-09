// Package otlp encodes metrics as an OTLP ExportMetricsServiceRequest in protobuf and posts it over HTTP, with the
// standard library only: delta sums and explicit-bucket histograms, one data point per recorded value.
package otlp

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

// Kind is the type of a metric: a monotonic delta sum or a delta histogram.
type Kind int

// The metric kinds.
const (
	Sum Kind = iota
	Histogram
)

// Attr is one attribute; Value is a string, a bool, an int64 or a float64.
type Attr struct {
	Key   string
	Value any
}

// Point is one recorded value and its attributes.
type Point struct {
	Attrs []Attr
	Value float64
}

// Metric is one instrument and the values recorded on it.
type Metric struct {
	Name, Description, Unit string
	Kind                    Kind
	Points                  []Point
}

// Batch is what one export sends: the resource attributes, the instrumentation scope and the metrics, over Start to End.
type Batch struct {
	Resource     []Attr
	Scope        string
	ScopeVersion string
	Start, End   time.Time
	Metrics      []Metric
}

// Bounds are the upper bounds, in milliseconds, of the histogram buckets.
var Bounds = []float64{10, 50, 100, 250, 500, 1000, 2500, 5000, 10000, 30000, 60000, 120000, 300000, 600000, 1800000}

// Encode returns b as the protobuf bytes of an ExportMetricsServiceRequest.
func Encode(b Batch) []byte {
	var resource, scope, scopeMetrics, resourceMetrics, req buf
	for _, a := range b.Resource {
		resource.msg(1, attr(a))
	}
	scope.str(1, b.Scope)
	scope.str(2, b.ScopeVersion)
	scopeMetrics.msg(1, scope.b)
	start, end := unixNano(b.Start), unixNano(b.End)
	for _, m := range b.Metrics {
		scopeMetrics.msg(2, metric(m, start, end))
	}
	resourceMetrics.msg(1, resource.b)
	resourceMetrics.msg(2, scopeMetrics.b)
	req.msg(1, resourceMetrics.b)
	return req.b
}

func metric(m Metric, start, end uint64) []byte {
	var out, data buf
	out.str(1, m.Name)
	out.str(2, m.Description)
	out.str(3, m.Unit)
	for _, p := range m.Points {
		var dp buf
		dp.fixed64(2, start)
		dp.fixed64(3, end)
		if m.Kind == Sum {
			dp.double(4, p.Value)
			for _, a := range p.Attrs {
				dp.msg(7, attr(a))
			}
		} else {
			dp.fixed64(4, 1)
			dp.double(5, p.Value)
			counts := make([]uint64, len(Bounds)+1)
			i, _ := slices.BinarySearch(Bounds, p.Value)
			counts[i] = 1
			dp.packedFixed64(6, counts)
			dp.packedDouble(7, Bounds)
			for _, a := range p.Attrs {
				dp.msg(9, attr(a))
			}
			dp.double(11, p.Value)
			dp.double(12, p.Value)
		}
		data.msg(1, dp.b)
	}
	data.varint(2, 1)
	if m.Kind == Sum {
		data.varint(3, 1)
		out.msg(7, data.b)
	} else {
		out.msg(9, data.b)
	}
	return out.b
}

func attr(a Attr) []byte {
	var kv, v buf
	kv.str(1, a.Key)
	switch x := a.Value.(type) {
	case string:
		v.strAlways(1, x)
	case bool:
		v.boolAlways(2, x)
	case int64:
		v.tag(3, 0)
		v.uvarint(twos(x))
	case int:
		v.tag(3, 0)
		v.uvarint(twos(int64(x)))
	case float64:
		v.tag(4, 1)
		v.b = binary.LittleEndian.AppendUint64(v.b, math.Float64bits(x))
	default:
		v.strAlways(1, fmt.Sprint(x))
	}
	kv.msg(2, v.b)
	return kv.b
}

func unixNano(t time.Time) uint64 {
	n := t.UnixNano()
	if n < 0 {
		return 0
	}
	return uint64(n)
}

func twos(x int64) uint64 {
	if x >= 0 {
		return uint64(x)
	}
	y := ^x
	if y < 0 {
		return 0
	}
	return math.MaxUint64 - uint64(y)
}

type buf struct{ b []byte }

func (w *buf) tag(field, wire uint64) { w.uvarint(field<<3 | wire) }

func (w *buf) uvarint(v uint64) { w.b = binary.AppendUvarint(w.b, v) }

func (w *buf) varint(field uint64, v uint64) {
	w.tag(field, 0)
	w.uvarint(v)
}

func (w *buf) bytes(field uint64, data []byte) {
	w.tag(field, 2)
	w.uvarint(uint64(len(data)))
	w.b = append(w.b, data...)
}

func (w *buf) msg(field uint64, data []byte) { w.bytes(field, data) }

func (w *buf) str(field uint64, s string) {
	if s != "" {
		w.bytes(field, []byte(s))
	}
}

func (w *buf) strAlways(field uint64, s string) { w.bytes(field, []byte(s)) }

func (w *buf) boolAlways(field uint64, v bool) {
	n := uint64(0)
	if v {
		n = 1
	}
	w.varint(field, n)
}

func (w *buf) fixed64(field uint64, v uint64) {
	w.tag(field, 1)
	w.b = binary.LittleEndian.AppendUint64(w.b, v)
}

func (w *buf) double(field uint64, v float64) { w.fixed64(field, math.Float64bits(v)) }

func (w *buf) packedFixed64(field uint64, vs []uint64) {
	var p []byte
	for _, v := range vs {
		p = binary.LittleEndian.AppendUint64(p, v)
	}
	w.bytes(field, p)
}

func (w *buf) packedDouble(field uint64, vs []float64) {
	bits := make([]uint64, len(vs))
	for i, v := range vs {
		bits[i] = math.Float64bits(v)
	}
	w.packedFixed64(field, bits)
}

// MetricsURL is the address metrics are posted to: endpoint itself when it has a path, else endpoint/v1/metrics.
func MetricsURL(endpoint string) (string, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return "", fmt.Errorf("the OTLP endpoint %q is not an https URL", endpoint)
	}
	if strings.Trim(u.Path, "/") == "" {
		u.Path = "/v1/metrics"
	}
	return u.String(), nil
}

// Post sends body to target as application/x-protobuf with headers, within timeout; a status other than 2xx is an
// error that never quotes a header.
func Post(ctx context.Context, client *http.Client, target string, headers map[string]string, body []byte, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	req.Header.Set("Content-Type", "application/x-protobuf")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("the OTLP endpoint answered %s", resp.Status)
	}
	return nil
}
