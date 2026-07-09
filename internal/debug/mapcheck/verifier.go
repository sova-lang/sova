// Package mapcheck implements the round-trip verifier from Phase 0.1
// of PLAN-debugger.md. It samples source positions across all Sova
// files listed in a source map, resolves each forward (Sova → JS)
// and backward (JS → Sova) through the map, and reports whether the
// round-trip lands on the same mapping unit it started from.
//
// The verifier is diagnostic, not gatekeeping. Its output tells us
// what fraction of positions our source maps cover and at what
// granularity — knowledge Phase 0.2 (sidecar design) and every
// downstream phase needs before touching a UI.
package mapcheck

import (
	"fmt"
	"math/rand/v2"
	"sort"
	"strings"

	"sova/internal/debug/sourcemap"
)

// Options controls how the verifier samples and reports.
type Options struct {
	// SamplesPerFile is how many random (line, col) positions to
	// draw from each source file. Zero means "all lines, column 0".
	SamplesPerFile int

	// Seed makes sampling reproducible across runs. Zero uses a
	// process-local seed (fine for interactive use; set for CI).
	Seed uint64
}

// Report is what Run returns. Meant to be pretty-printed and
// eyeballed — the fields carry both the raw counts and a
// per-file breakdown so we can see which sources have thin
// coverage.
type Report struct {
	TotalSampled          int
	ForwardResolved       int
	RoundTripped          int
	RoundTripDrift        int
	MissingReverseMapping int

	PerFile []FileStats

	// SampleGaps captures a handful of positions whose round-trip
	// failed, with the source-side coordinates and what the reverse
	// lookup returned instead. Capped at 10 entries so a bulk
	// failure doesn't spam the terminal.
	SampleGaps []GapExample
}

type FileStats struct {
	File            string
	Sampled         int
	ForwardResolved int
	RoundTripped    int
	Segments        int // how many segments the map has for this file
}

type GapExample struct {
	Source      sourcemap.Position
	Generated   sourcemap.Position
	ReverseTo   sourcemap.Position
	ReverseOK   bool
	Explanation string
}

// Verifier holds the parsed map + index and runs samples on demand.
type Verifier struct {
	Map     *sourcemap.SourceMap
	Index   *sourcemap.Index
	Options Options
}

// New builds a Verifier from a parsed source map. Caller owns the
// SourceMap; Verifier only holds a reference plus a query index.
func New(sm *sourcemap.SourceMap, opts Options) *Verifier {
	if opts.SamplesPerFile <= 0 {
		opts.SamplesPerFile = 50
	}

	return &Verifier{
		Map:     sm,
		Index:   sourcemap.NewIndex(sm),
		Options: opts,
	}
}

// Run walks every source in the map, draws SamplesPerFile positions
// from each, and probes both directions of the mapping. Positions
// are only sampled inside line ranges where the file's embedded
// content actually has text; if the map didn't embed content, we
// fall back to sampling lines 1..N for a heuristic N derived from
// the highest OriginalLine seen for that source.
func (v *Verifier) Run() Report {
	if v == nil || v.Index == nil || v.Map == nil {
		return Report{}
	}

	rng := rand.New(rand.NewPCG(v.Options.Seed, v.Options.Seed^0x9E3779B97F4A7C15))

	report := Report{}

	for _, source := range v.Map.Sources {
		stats := FileStats{File: source}

		lineHi, colHi := v.dimensionsFor(source)
		stats.Segments = v.segmentCountFor(source)

		if lineHi <= 0 {
			report.PerFile = append(report.PerFile, stats)
			continue
		}

		for i := 0; i < v.Options.SamplesPerFile; i++ {
			line := 1 + rng.IntN(lineHi)
			col := 0
			if colHi > 0 {
				col = rng.IntN(colHi)
			}

			outcome := v.probe(source, line, col)
			stats.Sampled++
			report.TotalSampled++

			if outcome.forwardResolved {
				stats.ForwardResolved++
				report.ForwardResolved++
			}

			if outcome.roundTripped {
				stats.RoundTripped++
				report.RoundTripped++
			} else if outcome.forwardResolved {
				report.RoundTripDrift++
				if outcome.reverseOK && len(report.SampleGaps) < 10 {
					report.SampleGaps = append(report.SampleGaps, GapExample{
						Source:      sourcemap.Position{File: source, Line: line, Column: col},
						Generated:   outcome.generated,
						ReverseTo:   outcome.reverseTo,
						ReverseOK:   true,
						Explanation: "reverse lookup snapped to a different source position",
					})
				} else if !outcome.reverseOK {
					report.MissingReverseMapping++
					if len(report.SampleGaps) < 10 {
						report.SampleGaps = append(report.SampleGaps, GapExample{
							Source:      sourcemap.Position{File: source, Line: line, Column: col},
							Generated:   outcome.generated,
							ReverseOK:   false,
							Explanation: "generated position has no reverse mapping",
						})
					}
				}
			}
		}

		report.PerFile = append(report.PerFile, stats)
	}

	sort.SliceStable(report.PerFile, func(i, j int) bool {
		return report.PerFile[i].File < report.PerFile[j].File
	})

	return report
}

type probeOutcome struct {
	forwardResolved bool
	roundTripped    bool
	reverseOK       bool
	generated       sourcemap.Position
	reverseTo       sourcemap.Position
}

// probe walks one sample through both directions and classifies the
// outcome. "Round-tripped" means the reverse landed on the SAME
// mapping unit we snapped to going forward — Source Map v3 is
// inherently lossy at the identifier level, so exact-position
// equality is the wrong test.
func (v *Verifier) probe(source string, line, col int) probeOutcome {
	src := sourcemap.Position{File: source, Line: line, Column: col}

	forwardSeg, ok := v.Index.SegmentAtSource(src)
	if !ok {
		return probeOutcome{}
	}

	gen, ok := v.Index.GeneratedPositionFor(src)
	if !ok {
		return probeOutcome{}
	}

	out := probeOutcome{
		forwardResolved: true,
		generated:       gen,
	}

	reverseSeg, ok := v.Index.SegmentAtGenerated(gen)
	if !ok {
		return out
	}

	out.reverseOK = true
	out.reverseTo = sourcemap.Position{
		File:   reverseSeg.Source,
		Line:   reverseSeg.OriginalLine,
		Column: reverseSeg.OriginalColumn,
	}

	if reverseSeg.Source == forwardSeg.Source &&
		reverseSeg.OriginalLine == forwardSeg.OriginalLine &&
		reverseSeg.OriginalColumn == forwardSeg.OriginalColumn {
		out.roundTripped = true
	}

	return out
}

// dimensionsFor tells the sampler how far up in (line, col) space to
// draw from for the given source. Prefers the file's embedded
// content; falls back to the highest OriginalLine any segment
// mentions.
func (v *Verifier) dimensionsFor(source string) (line, col int) {
	if content, ok := v.Map.SourcesContentFor(source); ok {
		lines := strings.Split(content, "\n")
		maxCol := 0
		for _, l := range lines {
			if len(l) > maxCol {
				maxCol = len(l)
			}
		}

		return len(lines), maxCol
	}

	// Fallback: highest OriginalLine seen for that file.
	max := 0
	for _, seg := range v.Map.Segments {
		if seg.HasSource && seg.Source == source && seg.OriginalLine > max {
			max = seg.OriginalLine
		}
	}

	return max, 0
}

func (v *Verifier) segmentCountFor(source string) int {
	n := 0
	for _, seg := range v.Map.Segments {
		if seg.HasSource && seg.Source == source {
			n++
		}
	}

	return n
}

// Format renders a Report as a human-readable multi-line string.
// Structured output (JSON) can be added by callers as needed;
// keeping this file interactive-focused.
func (r Report) Format() string {
	var b strings.Builder

	fmt.Fprintf(&b, "Sova source-map round-trip check\n")
	fmt.Fprintf(&b, "════════════════════════════════\n")
	fmt.Fprintf(&b, "sampled          : %d positions\n", r.TotalSampled)
	fmt.Fprintf(&b, "forward resolved : %d (%s)\n", r.ForwardResolved, pct(r.ForwardResolved, r.TotalSampled))
	fmt.Fprintf(&b, "round-tripped    : %d (%s)\n", r.RoundTripped, pct(r.RoundTripped, r.TotalSampled))
	fmt.Fprintf(&b, "reverse drift    : %d\n", r.RoundTripDrift)
	fmt.Fprintf(&b, "no reverse map   : %d\n", r.MissingReverseMapping)
	fmt.Fprintln(&b)

	fmt.Fprintf(&b, "per-file coverage\n")
	fmt.Fprintf(&b, "─────────────────\n")
	fmt.Fprintf(&b, "%-8s  %-6s  %-6s  %-6s  %s\n", "segments", "sample", "fwd", "round", "file")
	for _, s := range r.PerFile {
		fmt.Fprintf(&b, "%8d  %6d  %6d  %6d  %s\n", s.Segments, s.Sampled, s.ForwardResolved, s.RoundTripped, s.File)
	}

	if len(r.SampleGaps) > 0 {
		fmt.Fprintln(&b)
		fmt.Fprintf(&b, "gap examples (first %d):\n", len(r.SampleGaps))
		fmt.Fprintf(&b, "───────────────────────────\n")
		for _, g := range r.SampleGaps {
			fmt.Fprintf(&b, "  %s:%d:%d → gen %s:%d:%d",
				g.Source.File, g.Source.Line, g.Source.Column,
				g.Generated.File, g.Generated.Line, g.Generated.Column,
			)
			if g.ReverseOK {
				fmt.Fprintf(&b, " → %s:%d:%d", g.ReverseTo.File, g.ReverseTo.Line, g.ReverseTo.Column)
			} else {
				fmt.Fprintf(&b, " → <none>")
			}

			fmt.Fprintf(&b, "  (%s)\n", g.Explanation)
		}
	}

	return b.String()
}

func pct(num, denom int) string {
	if denom == 0 {
		return "0.0%"
	}

	return fmt.Sprintf("%.1f%%", 100*float64(num)/float64(denom))
}
