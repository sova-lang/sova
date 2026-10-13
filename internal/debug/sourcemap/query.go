package sourcemap

import (
	"sort"
)

type Position struct {
	File   string
	Line   int
	Column int
}

type Index struct {
	sm *SourceMap

	byGenerated []Segment

	bySource map[string][]Segment
}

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

func (i *Index) GeneratedPositionFor(pos Position) (Position, bool) {
	if i == nil {
		return Position{}, false
	}

	segs := i.bySource[pos.File]
	if len(segs) == 0 {
		return Position{}, false
	}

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

func (i *Index) Sources() []string {
	if i == nil || i.sm == nil {
		return nil
	}

	return i.sm.Sources
}
