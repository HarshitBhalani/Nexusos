//go:build integration

package integration

import (
	"strings"
	"testing"

	"github.com/nexusos/nexusos/server/internal/platform/metrics"
)

// The alert rules in deploy/monitoring/alerts.yml are written against these
// series; served requests must show up under their route pattern.
func TestRequestMetricsRecorded(t *testing.T) {
	a := newApp(t, relaxedPolicy())
	w := newShopWorld(t, a, "Metrics Shop")
	var c idv
	a.do(t, "POST", "/customers", map[string]any{"name": "Metered Buyer", "type": "retail"}, w.tok).must(t, 201).into(t, &c)
	a.do(t, "GET", "/customers/"+c.ID, nil, w.tok).must(t, 200)

	var b strings.Builder
	if err := metrics.Default.Write(&b); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	for _, want := range []string{
		`route="/api/v1/customers/{id}",status="200"`,
		"# TYPE http_request_duration_seconds histogram",
		`http_request_duration_seconds_bucket{service=`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("metrics missing %q", want)
		}
	}
}
