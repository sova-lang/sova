package mapcheck

import (
	"strings"
	"testing"

	"sova/internal/debug/sourcemap"
)

// TestRunOnCompleteMap builds a map that has ONE mapping per line
// in each source. Every sampled position should round-trip.
func TestRunOnCompleteMap(t *testing.T) {
	sm := &sourcemap.SourceMap{
		Version: 3,
		File:    "output.js",
		Sources: []string{"a.sova", "b.sova"},
		SourcesContent: []string{
			"line1\nline2\nline3\n",
			"only-line\n",
		},
	}

	// One mapping per (source, line) — the sampler picks column 0..maxCol,
	// and the query snaps back to the mapping at column 0.
	for i, src := range sm.Sources {
		for line := 1; line <= 3; line++ {
			if src == "b.sova" && line > 1 {
				break
			}

			sm.Segments = append(sm.Segments, sourcemap.Segment{
				GeneratedLine:   len(sm.Segments) + 1,
				GeneratedColumn: 0,
				HasSource:       true,
				Source:          src,
				OriginalLine:    line,
				OriginalColumn:  0,
			})
		}

		_ = i
	}

	v := New(sm, Options{SamplesPerFile: 20, Seed: 42})
	r := v.Run()

	if r.TotalSampled == 0 {
		t.Fatalf("expected samples, got 0")
	}

	// With mapping at col 0 on every line and samples across col
	// 0..maxCol, every sample should snap back to (line, 0).
	if r.ForwardResolved != r.TotalSampled {
		t.Errorf("expected all samples to resolve forward; got %d/%d", r.ForwardResolved, r.TotalSampled)
	}

	if r.RoundTripped != r.ForwardResolved {
		t.Errorf("expected all forward-resolved samples to round-trip; got %d/%d", r.RoundTripped, r.ForwardResolved)
	}
}

// TestRunOnEmptyMap: no segments, no samples resolve.
func TestRunOnEmptyMap(t *testing.T) {
	sm := &sourcemap.SourceMap{
		Version:        3,
		File:           "output.js",
		Sources:        []string{"a.sova"},
		SourcesContent: []string{"one\ntwo\nthree\n"},
	}

	v := New(sm, Options{SamplesPerFile: 5, Seed: 1})
	r := v.Run()

	if r.ForwardResolved != 0 {
		t.Errorf("no mappings but %d forward-resolved", r.ForwardResolved)
	}
}

func TestFormatContainsHeaderAndRows(t *testing.T) {
	r := Report{
		TotalSampled:    50,
		ForwardResolved: 40,
		RoundTripped:    30,
		PerFile: []FileStats{
			{File: "a.sova", Segments: 3, Sampled: 30, ForwardResolved: 25, RoundTripped: 20},
			{File: "b.sova", Segments: 1, Sampled: 20, ForwardResolved: 15, RoundTripped: 10},
		},
	}

	out := r.Format()
	if !strings.Contains(out, "round-tripped") {
		t.Errorf("format missing round-tripped row")
	}

	if !strings.Contains(out, "a.sova") || !strings.Contains(out, "b.sova") {
		t.Errorf("format missing per-file rows")
	}
}
