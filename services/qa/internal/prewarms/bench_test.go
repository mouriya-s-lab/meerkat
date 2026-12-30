package prewarms

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/mouriya-s-lab/meerkat/services/qa/internal/checkout"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/config"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/sessions"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/sessions/synth"
)

func BenchmarkForkSource(b *testing.B) {
	for _, c := range []struct{ n, lineBytes int }{{10, 16 << 10}, {40, 16 << 10}, {40, 128 << 10}} {
		n := c.n
		b.Run(fmt.Sprintf("N=%d/line=%dKiB", n, c.lineBytes>>10), func(b *testing.B) {
			dir := b.TempDir()
			id := config.PrewarmID("a", "o/code", "m")
			w, err := synth.WriteDir(dir, synth.Layout{
				Prewarm: id, Model: "m", N: n, FileBytes: 256 << 10, LineBytes: c.lineBytes, QuestionFrom: 1000,
				Start: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC),
			})
			if err != nil {
				b.Fatal(err)
			}
			cfg := &config.Config{
				Runtime: config.Runtime{SessionsDir: dir, MaxConcurrentWarmups: 1},
				Goals:   config.Goals{Prewarm: config.Goal{CompletionTools: []string{"meerkat_prewarm_ready"}}},
			}
			m := New(context.Background(), cfg, sessions.NewRegistry(config.LaunchLink{}, sessions.Runners{}), checkout.New(filepath.Join(dir, "checkouts")))
			b.ReportAllocs()
			for b.Loop() {
				f, err := m.ForkSource(id)
				if err != nil || f == nil || f.ID != w.Ready {
					b.Fatal(f, err)
				}
			}
		})
	}
}
