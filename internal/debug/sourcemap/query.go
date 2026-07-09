package sourcemap

import (
	"sort"
)

// Position is what tools speak in: a Sova (or JS) location as line
// + column + file, using the same 1-based line / 0-based column
// convention as Source Map v3.
type Position struct {
	File   string
	Line   int
	Column int
}

// Index is a query-optimised view of a SourceMap. Build it once and
// reuse for every lookup — construction is O(n log n), each lookup
// is O(log n).
type Index struct {
	sm *SourceMap

	// byGenerated is Segments sorted by (line, column) — matches
	// SourceMap.Segments layout by construction, but we hold it
	// separately so the SourceMap struct stays inspectable.
	byGenerated []Segment

	// bySource maps each source file to that source's segments
	// sorted by (originalLine, originalColumn). A single source
	// position can appear multiple times if the emitter mapped it
	// to more than one generated position (uncommon for us, but
	// legal in v3).
	bySource map[string][]Segment
}

// NewIndex builds a bidirectional index for a parsed SourceMap.
func NewIndex(sm *SourceMap) *Index {
	if sm == nil {
		return &Index{}
	}

	byGen := make([]Segment, len(sm.Segments))
	copy(byGen, sm.Segments)

	bySource := map[string][]Segment{}
	for _, seg := range sm.Segments {
		if !seg.HasSource {
			continue
		}

		bySource[seg.Source] = append(bySource[seg.Source], seg)
	}

	for src, segs := range bySource {
		sort.SliceStable(segs, func(i, j int) bool {
			if segs[i].OriginalLine != segs[j].OriginalLine {
				return segs[i].OriginalLine < segs[j].OriginalLine
			}

			return segs[i].OriginalColumn < segs[j].OriginalColumn
		})
		bySource[src] = segs
	}

	return &Index{
		sm:          sm,
		byGenerated: byGen,
		bySource:    bySource,
	}
}

// GeneratedPositionFor takes a Sova (or other source-side) position
// and returns the emitted position it maps to. When multiple source
// positions cluster inside one mapping unit, the last one that
// starts on-or-before `pos` wins — this matches how V8 resolves
// breakpoints against source maps.
//
// Returns ok=false when the source file has no mappings at all, or
// when `pos.Line` is before the first mapping for that file.
func (i *Index) GeneratedPositionFor(pos Position) (Position, bool) {
	if i == nil {
		return Position{}, false
	}

	segs := i.bySource[pos.File]
	if len(segs) == 0 {
		return Position{}, false
	}

	// binary search: largest segment with (OriginalLine, OriginalColumn)
	// <= (pos.Line, pos.Column).
	target := sort.Search(len(segs), func(k int) bool {
		if segs[k].OriginalLine != pos.Line {
			return segs[k].OriginalLine > pos.Line
		}

		return segs[k].OriginalColumn > pos.Column
	})

	if target == 0 {
		return Position{}, false
	}

	seg := segs[target-1]
	return Position{
		File:   i.sm.File,
		Line:   seg.GeneratedLine,
		Column: seg.GeneratedColumn,
	}, true
}

// OriginalPositionFor takes a generated (JS) position and returns
// the source-side position it maps back to. Same "last-mapping-on-
// or-before" tie-breaking rule as `GeneratedPositionFor`.
//
// Returns ok=false when there's no mapping for the given generated
// line, or when the position is before the first mapping on the
// line.
func (i *Index) OriginalPositionFor(pos Position) (Position, bool) {
	if i == nil || len(i.byGenerated) == 0 {
		return Position{}, false
	}

	target := sort.Search(len(i.byGenerated), func(k int) bool {
		if i.byGenerated[k].GeneratedLine != pos.Line {
			return i.byGenerated[k].GeneratedLine > pos.Line
		}

		return i.byGenerated[k].GeneratedColumn > pos.Column
	})

	if target == 0 {
		return Position{}, false
	}

	seg := i.byGenerated[target-1]
	if !seg.HasSource {
		return Position{}, false
	}

	return Position{
		File:   seg.Source,
		Line:   seg.OriginalLine,
		Column: seg.OriginalColumn,
	}, true
}

// SegmentAtSource returns the underlying mapping segment for a
// source position, or ok=false when there's no mapping unit that
// covers it. Useful for coverage-style analysis where the caller
// wants to see WHICH mapping absorbed a lookup.
func (i *Index) SegmentAtSource(pos Position) (Segment, bool) {
	segs := i.bySource[pos.File]
	if len(segs) == 0 {
		return Segment{}, false
	}

	target := sort.Search(len(segs), func(k int) bool {
		if segs[k].OriginalLine != pos.Line {
			return segs[k].OriginalLine > pos.Line
		}

		return segs[k].OriginalColumn > pos.Column
	})

	if target == 0 {
		return Segment{}, false
	}

	return segs[target-1], true
}

// SegmentAtGenerated is the inverse of SegmentAtSource.
func (i *Index) SegmentAtGenerated(pos Position) (Segment, bool) {
	if len(i.byGenerated) == 0 {
		return Segment{}, false
	}

	target := sort.Search(len(i.byGenerated), func(k int) bool {
		if i.byGenerated[k].GeneratedLine != pos.Line {
			return i.byGenerated[k].GeneratedLine > pos.Line
		}

		return i.byGenerated[k].GeneratedColumn > pos.Column
	})

	if target == 0 {
		return Segment{}, false
	}

	return i.byGenerated[target-1], true
}

// SourceContent returns the content the source map embedded for
// `source`, or ("", false) when no `sourcesContent` entry exists at
// that index. Callers who want the raw file on disk should fall
// back to `os.ReadFile` themselves.
func (i *Index) SourceContent(source string) (string, bool) {
	if i.sm == nil || len(i.sm.SourcesContent) == 0 {
		return "", false
	}

	for idx, s := range i.sm.Sources {
		if s == source && idx < len(i.sm.SourcesContent) {
			return i.sm.SourcesContent[idx], true
		}
	}

	return "", false
}

// Sources returns the list of source files the map covers, in the
// order they appear in the map's `sources` array.
func (i *Index) Sources() []string {
	if i == nil || i.sm == nil {
		return nil
	}

	return i.sm.Sources
}
