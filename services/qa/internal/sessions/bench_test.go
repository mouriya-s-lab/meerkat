package sessions

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/mouriya-s-lab/meerkat/services/qa/internal/config"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/sessions/synth"
)

const benchPrewarm = "a.o__code.m"

func benchLayout(n, lineBytes int) synth.Layout {
	return synth.Layout{
		Prewarm: benchPrewarm, Model: "m", N: n, FileBytes: 256 << 10, LineBytes: lineBytes, QuestionFrom: 1000,
		Start: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC),
	}
}

func benchDir(b *testing.B, c benchCase) (string, synth.Written) {
	b.Helper()
	dir := b.TempDir()
	w, err := synth.WriteDir(dir, benchLayout(c.n, c.lineBytes))
	if err != nil {
		b.Fatal(err)
	}
	return dir, w
}

var benchCompletions = map[Kind][]string{
	KindPrewarm: {"meerkat_prewarm_ready"}, KindLookup: {"meerkat_return_facts"}, KindQuestion: {"meerkat_reply", "meerkat_replace", "meerkat_escalate"},
}

func BenchmarkParseFile(b *testing.B) {
	dir := b.TempDir()
	l := benchLayout(0, 64<<10)
	l.FileBytes = 1 << 20
	if _, err := synth.WriteDir(dir, l); err != nil {
		b.Fatal(err)
	}
	files, err := filepath.Glob(filepath.Join(dir, "prewarms", benchPrewarm, "*.jsonl"))
	if err != nil || len(files) != 1 {
		b.Fatalf("files = %v %v", files, err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := ParseFile(files[0]); err != nil {
			b.Fatal(err)
		}
	}
}

type benchCase struct{ n, lineBytes int }

func (c benchCase) String() string { return fmt.Sprintf("N=%d/line=%dKiB", c.n, c.lineBytes>>10) }

var benchCases = []benchCase{{10, 16 << 10}, {40, 16 << 10}, {40, 128 << 10}}

func BenchmarkFindFile(b *testing.B) {
	for _, c := range benchCases {
		b.Run(c.String(), func(b *testing.B) {
			dir, w := benchDir(b, c)
			id := w.Lookups[c.n/2]
			b.ReportAllocs()
			for b.Loop() {
				if _, ok, err := FindFile(dir, id); err != nil || !ok {
					b.Fatal(ok, err)
				}
			}
		})
	}
}

func BenchmarkList(b *testing.B) {
	for _, c := range benchCases {
		b.Run(c.String(), func(b *testing.B) {
			dir, _ := benchDir(b, c)
			r := NewRegistry(config.LaunchLink{}, Runners{})
			b.ReportAllocs()
			for b.Loop() {
				if list, err := r.List(dir, benchCompletions, 5); err != nil || len(list) != 5 {
					b.Fatal(len(list), err)
				}
			}
		})
	}
}
