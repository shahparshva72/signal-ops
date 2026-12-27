package workspace

import (
	"testing"

	"github.com/shahparshva72/signal-ops/apps/api/internal/signals"
)

func TestCorrelationWeights(t *testing.T) {
	a := signals.Metadata{Trace: "a", Service: "api", Endpoint: "/pay", Error: "timeout", Release: "2", Attributes: map[string]string{"zone": "a", "tier": "app"}}
	for _, tc := range []struct {
		b    signals.Metadata
		want int
	}{
		{signals.Metadata{}, 0}, {signals.Metadata{Trace: "a"}, 100}, {signals.Metadata{Release: "2"}, 10},
		{signals.Metadata{Service: "api", Endpoint: "/pay"}, 75}, {signals.Metadata{Service: "api", Error: "timeout"}, 75},
		{signals.Metadata{Attributes: a.Attributes}, 15}, {a, 100},
	} {
		if score, _ := scoreSignals(a, tc.b, "one", "two"); score != tc.want {
			t.Fatal(tc, score)
		}
	}
	if score, _ := scoreSignals(signals.Metadata{}, signals.Metadata{}, "Timeout", "timeout"); score != 75 {
		t.Fatal(score)
	}
}
