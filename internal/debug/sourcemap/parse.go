package sourcemap

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
)

// Segment is one entry decoded from a Source Map v3 mappings field.
// Fields are absolute (not delta-encoded); we resolve deltas during
// Parse so downstream consumers can treat each segment as
// independent.
type Segment struct {
	// GeneratedLine is 1-based; matches editor/tool conventions.
	GeneratedLine int
	// GeneratedColumn is 0-based; matches Source Map v3 conventions.
	GeneratedColumn int

	// HasSource distinguishes segments that only carry a generated
	// position from segments that also carry an original mapping.
	// The spec allows a single VLQ field ("column-only") segments
	// which act as "unmap this generated position".
	HasSource bool
	Source    string
	// OriginalLine is 1-based (converted from the spec's 0-based
	// field on the way in). Only meaningful when HasSource.
	OriginalLine int
	// OriginalColumn is 0-based. Only meaningful when HasSource.
	OriginalColumn int

	// HasName / Name carry the optional NAME_INDEX field. Only
	// meaningful when HasName. Name is the string from the map's
	// `names` array, resolved during Parse.
	HasName bool
	Name    string
}

// SourceMap is the parsed form of a Source Map v3 document. Segments
// are stored in generated-position order (line ascending, then
// column ascending within each line).
type SourceMap struct {
	Version        int
	File           string
	SourceRoot     string
	Sources        []string
	SourcesContent []string
	Names          []string
	Segments       []Segment
}

// SourcesContentFor returns the embedded content the map carries
// for `source`, or ("", false) when nothing was embedded for that
// name. Callers who want the raw file off disk should fall back to
// os.ReadFile themselves.
func (sm *SourceMap) SourcesContentFor(source string) (string, bool) {
	if sm == nil || len(sm.SourcesContent) == 0 {
		return "", false
	}

	for i, s := range sm.Sources {
		if s == source && i < len(sm.SourcesContent) {
			return sm.SourcesContent[i], true
		}
	}

	return "", false
}

// rawSourceMap is the JSON envelope we unmarshal into before
// decoding the VLQ mappings.
type rawSourceMap struct {
	Version        int      `json:"version"`
	File           string   `json:"file"`
	SourceRoot     string   `json:"sourceRoot"`
	Sources        []string `json:"sources"`
	SourcesContent []string `json:"sourcesContent"`
	Names          []string `json:"names"`
	Mappings       string   `json:"mappings"`
}

// ParseFile reads and parses a Source Map v3 file from disk.
func ParseFile(path string) (*SourceMap, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("sourcemap: read %q: %w", path, err)
	}

	return Parse(data)
}

// Parse decodes a Source Map v3 JSON document.
func Parse(data []byte) (*SourceMap, error) {
	var raw rawSourceMap
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("sourcemap: json: %w", err)
	}

	if raw.Version != 3 {
		return nil, fmt.Errorf("sourcemap: unsupported version %d (only v3)", raw.Version)
	}

	segments, err := decodeMappings(raw.Mappings, raw.Sources, raw.Names)
	if err != nil {
		return nil, err
	}

	return &SourceMap{
		Version:        raw.Version,
		File:           raw.File,
		SourceRoot:     raw.SourceRoot,
		Sources:        raw.Sources,
		SourcesContent: raw.SourcesContent,
		Names:          raw.Names,
		Segments:       segments,
	}, nil
}

// decodeMappings walks the ';'-separated line groups, ','-separated
// segment groups, and reconstructs absolute positions from the VLQ
// delta encoding.
func decodeMappings(mappings string, sources, names []string) ([]Segment, error) {
	if mappings == "" {
		return nil, nil
	}

	var (
		out          []Segment
		genLine      = 1
		genCol       = 0
		sourceIdx    = 0
		originalLine = 0
		originalCol  = 0
		nameIdx      = 0
	)

	lineIdx := 0
	segIdx := 0

	rest := mappings
	for len(rest) > 0 {
		switch rest[0] {
		case ';':
			genLine++
			genCol = 0
			lineIdx++
			segIdx = 0
			rest = rest[1:]
			continue
		case ',':
			segIdx++
			rest = rest[1:]
			continue
		}

		fields, next, err := readSegmentFields(rest)
		if err != nil {
			return nil, fmt.Errorf("sourcemap: line %d, segment %d: %w", lineIdx+1, segIdx+1, err)
		}

		rest = next

		if len(fields) == 0 {
			continue
		}

		genCol += fields[0]

		seg := Segment{
			GeneratedLine:   genLine,
			GeneratedColumn: genCol,
		}

		switch len(fields) {
		case 1:
			// column-only ("unmap") segment.
		case 4, 5:
			sourceIdx += fields[1]
			originalLine += fields[2]
			originalCol += fields[3]

			if sourceIdx < 0 || sourceIdx >= len(sources) {
				return nil, fmt.Errorf("sourcemap: line %d, segment %d: source index %d out of range (%d sources)", lineIdx+1, segIdx+1, sourceIdx, len(sources))
			}

			seg.HasSource = true
			seg.Source = sources[sourceIdx]
			seg.OriginalLine = originalLine + 1
			seg.OriginalColumn = originalCol

			if len(fields) == 5 {
				nameIdx += fields[4]
				if nameIdx < 0 || nameIdx >= len(names) {
					return nil, fmt.Errorf("sourcemap: line %d, segment %d: name index %d out of range (%d names)", lineIdx+1, segIdx+1, nameIdx, len(names))
				}

				seg.HasName = true
				seg.Name = names[nameIdx]
			}

		default:
			return nil, fmt.Errorf("sourcemap: line %d, segment %d: %d fields (must be 1, 4, or 5)", lineIdx+1, segIdx+1, len(fields))
		}

		out = append(out, seg)
	}

	// Segments are already in generated order thanks to the walk,
	// but callers rely on it for binary search — assert.
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].GeneratedLine != out[j].GeneratedLine {
			return out[i].GeneratedLine < out[j].GeneratedLine
		}

		return out[i].GeneratedColumn < out[j].GeneratedColumn
	})

	return out, nil
}

// readSegmentFields pulls consecutive VLQ integers out of s until it
// hits a segment or line separator (',' or ';') or end-of-input.
// Returns the decoded fields plus the un-drained tail.
func readSegmentFields(s string) ([]int, string, error) {
	var fields []int
	for len(s) > 0 && s[0] != ',' && s[0] != ';' {
		v, next, err := DecodeVLQ(s)
		if err != nil {
			return nil, s, err
		}

		fields = append(fields, v)
		s = next
	}

	return fields, s, nil
}
