package questions

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/mouriya-s-lab/meerkat/services/qa/internal/checkout"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/config"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/prewarms"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/sessions"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/sessions/synth"
)

func BenchmarkClaim(b *testing.B) {
	for _, c := range []struct{ n, lineBytes int }{{10, 16 << 10}, {40, 16 << 10}, {40, 128 << 10}} {
		n := c.n
		b.Run(fmt.Sprintf("N=%d/line=%dKiB", n, c.lineBytes>>10), func(b *testing.B) {
			dir := b.TempDir()
			prewarm := config.PrewarmID("a", "o/code", "m")
			if _, err := synth.WriteDir(dir, synth.Layout{
				Prewarm: prewarm, Model: "m", N: n, FileBytes: 256 << 10, LineBytes: c.lineBytes, QuestionFrom: 1000,
				Start: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC),
			}); err != nil {
				b.Fatal(err)
			}
			cfg := &config.Config{
				Runtime: config.Runtime{SessionsDir: dir, MaxConcurrentQuestions: 1},
				Goals:   config.Goals{Question: config.Goal{CompletionTools: []string{"meerkat_reply", "meerkat_replace", "meerkat_escalate"}}},
			}
			reg := sessions.NewRegistry(config.LaunchLink{}, sessions.Runners{})
			ctx := context.Background()
			r, err := New(ctx, cfg, reg, prewarms.New(ctx, cfg, reg, checkout.New(filepath.Join(dir, "checkouts"))), nil)
			if err != nil {
				b.Fatal(err)
			}
			if ok, err := r.claim(1000); err != nil || ok {
				b.Fatalf("claim(done question) = %v %v", ok, err)
			}
			b.ReportAllocs()
			for b.Loop() {
				if ok, err := r.claim(1); err != nil || !ok {
					b.Fatal(ok, err)
				}
				r.release(1)
			}
		})
	}
}
