package sourcemap

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
)

type Segment struct {
	GeneratedLine   int
	GeneratedColumn int

	HasSource      bool
	Source         string
	OriginalLine   int
	OriginalColumn int

	HasName bool
	Name    string
}

type SourceMap struct {
	Version        int
	File           string
	SourceRoot     string
	Sources        []string
	SourcesContent []string
	Names          []string
	Segments       []Segment
}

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

type rawSourceMap struct {
	Version        int      `json:"version"`
	File           string   `json:"file"`
	SourceRoot     string   `json:"sourceRoot"`
	Sources        []string `json:"sources"`
	SourcesContent []string `json:"sourcesContent"`
	Names          []string `json:"names"`
	Mappings       string   `json:"mappings"`
}

func ParseFile(path string) (*SourceMap, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("sourcemap: read %q: %w", path, err)
	}

	return Parse(data)
}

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

	sort.SliceStable(out, func(i, j int) bool {
		if out[i].GeneratedLine != out[j].GeneratedLine {
			return out[i].GeneratedLine < out[j].GeneratedLine
		}

		return out[i].GeneratedColumn < out[j].GeneratedColumn
	})

	return out, nil
}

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
