package otlp_test

import (
	"context"
	"encoding/binary"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/versatile-sh/shinsoku/otlp"
)

type field struct {
	num  int
	wire int
	val  uint64
	data []byte
}

func fields(t *testing.T, b []byte) []field {
	t.Helper()
	var out []field
	for len(b) > 0 {
		tag, n := binary.Uvarint(b)
		if n <= 0 {
			t.Fatalf("bad tag in %x", b)
		}
		b = b[n:]
		f := field{num: int(tag >> 3), wire: int(tag & 7)}
		switch f.wire {
		case 0:
			v, n := binary.Uvarint(b)
			if n <= 0 {
				t.Fatalf("bad varint")
			}
			f.val, b = v, b[n:]
		case 1:
			f.val, b = binary.LittleEndian.Uint64(b), b[8:]
		case 2:
			l, n := binary.Uvarint(b)
			if n <= 0 || int(l) > len(b[n:]) {
				t.Fatalf("bad length")
			}
			f.data, b = b[n:n+int(l)], b[n+int(l):]
		default:
			t.Fatalf("wire type %d", f.wire)
		}
		out = append(out, f)
	}
	return out
}

func only(t *testing.T, fs []field, num int) []field {
	t.Helper()
	var out []field
	for _, f := range fs {
		if f.num == num {
			out = append(out, f)
		}
	}
	return out
}

func one(t *testing.T, fs []field, num int) field {
	t.Helper()
	got := only(t, fs, num)
	if len(got) != 1 {
		t.Fatalf("field %d occurs %d times", num, len(got))
	}
	return got[0]
}

func attrs(t *testing.T, kvs []field) map[string]field {
	t.Helper()
	out := map[string]field{}
	for _, kv := range kvs {
		f := fields(t, kv.data)
		out[string(one(t, f, 1).data)] = fields(t, one(t, f, 2).data)[0]
	}
	return out
}

func TestEncodeFollowsTheMetricsProto(t *testing.T) {
	start := time.Unix(100, 0)
	b := otlp.Batch{
		Resource: []otlp.Attr{{Key: "service.name", Value: "turborepo"}},
		Scope:    "turborepo", ScopeVersion: "1.2.3", Start: start, End: start.Add(2 * time.Second),
		Metrics: []otlp.Metric{
			{Name: "runs", Kind: otlp.Sum, Points: []otlp.Point{{Attrs: []otlp.Attr{{Key: "code", Value: int64(-1)}, {Key: "ok", Value: true}}, Value: 3}}},
			{Name: "wall", Unit: "ms", Kind: otlp.Histogram, Points: []otlp.Point{{Attrs: []otlp.Attr{{Key: "f", Value: 1.5}}, Value: 75}}},
		},
	}
	rm := fields(t, one(t, fields(t, otlp.Encode(b)), 1).data)
	res := attrs(t, only(t, fields(t, one(t, rm, 1).data), 1))
	if string(res["service.name"].data) != "turborepo" {
		t.Fatalf("resource %v", res)
	}
	sm := fields(t, one(t, rm, 2).data)
	scope := fields(t, one(t, sm, 1).data)
	if string(one(t, scope, 1).data) != "turborepo" || string(one(t, scope, 2).data) != "1.2.3" {
		t.Fatalf("scope %v", scope)
	}
	metrics := only(t, sm, 2)
	if len(metrics) != 2 {
		t.Fatalf("%d metrics", len(metrics))
	}
	sum := fields(t, metrics[0].data)
	if string(one(t, sum, 1).data) != "runs" {
		t.Fatalf("name %q", one(t, sum, 1).data)
	}
	data := fields(t, one(t, sum, 7).data)
	if one(t, data, 2).val != 1 || one(t, data, 3).val != 1 {
		t.Fatalf("a sum is a delta and monotonic: %v", data)
	}
	dp := fields(t, one(t, data, 1).data)
	if one(t, dp, 2).val != uint64(start.UnixNano()) || one(t, dp, 3).val != uint64(start.Add(2*time.Second).UnixNano()) {
		t.Fatalf("times %v", dp)
	}
	if math.Float64frombits(one(t, dp, 4).val) != 3 {
		t.Fatalf("as_double %v", one(t, dp, 4))
	}
	a := attrs(t, only(t, dp, 7))
	if a["code"].num != 3 || a["code"].val != math.MaxUint64 || a["ok"].num != 2 || a["ok"].val != 1 {
		t.Fatalf("attributes %v", a)
	}
	hist := fields(t, metrics[1].data)
	if string(one(t, hist, 3).data) != "ms" {
		t.Fatalf("unit %v", hist)
	}
	hdata := fields(t, one(t, hist, 9).data)
	if one(t, hdata, 2).val != 1 {
		t.Fatalf("a histogram is a delta")
	}
	hp := fields(t, one(t, hdata, 1).data)
	if one(t, hp, 4).val != 1 || math.Float64frombits(one(t, hp, 5).val) != 75 {
		t.Fatalf("count and sum %v", hp)
	}
	counts, bounds := one(t, hp, 6).data, one(t, hp, 7).data
	if len(counts) != 8*(len(otlp.Bounds)+1) || len(bounds) != 8*len(otlp.Bounds) {
		t.Fatalf("%d counts bytes and %d bounds bytes", len(counts), len(bounds))
	}
	for i := range len(otlp.Bounds) + 1 {
		want := uint64(0)
		if i == 2 {
			want = 1
		}
		if got := binary.LittleEndian.Uint64(counts[8*i:]); got != want {
			t.Errorf("bucket %d holds %d, want %d", i, got, want)
		}
	}
	if f := attrs(t, only(t, hp, 9))["f"]; f.num != 4 || math.Float64frombits(f.val) != 1.5 {
		t.Fatalf("double attribute %v", f)
	}
}

func TestMetricsURLAddsThePathAndRefusesPlainHTTP(t *testing.T) {
	for in, want := range map[string]string{
		"https://c.example.com:4318":             "https://c.example.com:4318/v1/metrics",
		"https://c.example.com:4318/":            "https://c.example.com:4318/v1/metrics",
		"https://c.example.com/custom/v1/metric": "https://c.example.com/custom/v1/metric",
	} {
		if got, err := otlp.MetricsURL(in); err != nil || got != want {
			t.Errorf("%s: %q %v, want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"http://c.example.com", "c.example.com:4318", ""} {
		if _, err := otlp.MetricsURL(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

func TestPostSendsProtobufAndHidesHeadersOnFailure(t *testing.T) {
	var got *http.Request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()
	err := otlp.Post(context.Background(), srv.Client(), srv.URL+"/v1/metrics", map[string]string{"X-Key": "s3cret"}, []byte{1}, time.Second)
	if err == nil || strings.Contains(err.Error(), "s3cret") || !strings.Contains(err.Error(), "403") {
		t.Fatalf("error %v", err)
	}
	if got.Header.Get("Content-Type") != "application/x-protobuf" || got.Header.Get("X-Key") != "s3cret" || got.Method != http.MethodPost {
		t.Fatalf("request %s %v", got.Method, got.Header)
	}
}
