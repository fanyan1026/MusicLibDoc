package jobs

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func TestAutoScrapeBatchSizeFromSnapshot(t *testing.T) {
	cases := []struct {
		name string
		cfg  *store.Config
		want int
	}{
		{name: "nil falls back to default", cfg: nil, want: 200},
		{name: "configured value", cfg: store.ConfigFromObj(store.Obj{"auto_scrape": map[string]any{"max_batch": 50}}), want: 50},
		{name: "zero clamps to one", cfg: store.ConfigFromObj(store.Obj{"auto_scrape": map[string]any{"max_batch": 0}}), want: 1},
		{name: "large value clamps to 1000", cfg: store.ConfigFromObj(store.Obj{"auto_scrape": map[string]any{"max_batch": 5000}}), want: 1000},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := autoScrapeBatchSize(tc.cfg); got != tc.want {
				t.Fatalf("autoScrapeBatchSize = %d, want %d", got, tc.want)
			}
		})
	}
}
