package metrics

import (
	"strings"
	"testing"
	"time"
)

func TestRegistryWritesPrometheusText(t *testing.T) {
	r := New("nexusos-api")
	r.Add("http_requests_total", "HTTP requests served.", 1, Labels{"method", "GET", "route", "/a", "status", "200"})
	r.Add("http_requests_total", "HTTP requests served.", 2, Labels{"method", "GET", "route", "/a", "status", "200"})
	r.Observe("http_request_duration_seconds", "HTTP request latency.", 0.25, Labels{"method", "GET"})
	r.Observe("http_request_duration_seconds", "HTTP request latency.", 20, Labels{"method", "GET"})
	r.Gauge("nexusos_db_pool_max_conns", "Max pool connections.", func() float64 { return 20 })
	r.Add("odd", "Label escaping.", 1, Labels{"v", "a\"b\\c"})

	var b strings.Builder
	if err := r.Write(&b); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	for _, want := range []string{
		"# TYPE http_requests_total counter\n",
		`http_requests_total{service="nexusos-api",method="GET",route="/a",status="200"} 3`,
		`http_request_duration_seconds_bucket{service="nexusos-api",method="GET",le="0.2"} 0`,
		`http_request_duration_seconds_bucket{service="nexusos-api",method="GET",le="0.3"} 1`,
		`http_request_duration_seconds_bucket{service="nexusos-api",method="GET",le="10"} 1`,
		`http_request_duration_seconds_bucket{service="nexusos-api",method="GET",le="+Inf"} 2`,
		`http_request_duration_seconds_sum{service="nexusos-api",method="GET"} 20.25`,
		`http_request_duration_seconds_count{service="nexusos-api",method="GET"} 2`,
		`nexusos_db_pool_max_conns{service="nexusos-api"} 20`,
		`odd{service="nexusos-api",v="a\"b\\c"} 1`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

func TestDefaultHelpers(t *testing.T) {
	ObserveHTTP("POST", "/x", 500, 30*time.Millisecond)
	RefreshReuse()
	JobFailed("outbox:dispatch")
	var b strings.Builder
	_ = Default.Write(&b)
	for _, want := range []string{"nexusos_auth_refresh_reuse_total{", `nexusos_jobs_failed_total{service="nexusos",type="outbox:dispatch"} 1`, `status="500"`} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("missing %q", want)
		}
	}
}
