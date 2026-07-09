package jsgen

import (
	"encoding/json"
	"strings"
)

type SourcePosition struct {
	Line       int
	Column     int
	SourceFile string
	// Name is the optional Sova identifier the mapping "belongs to".
	// Used to populate the Source Map v3 `names` section — Chrome
	// DevTools displays it as the local's friendly name in the
	// Locals panel instead of the mangled JS identifier. Empty when
	// no meaningful name is associated with the position.
	Name string
}

type Mapping struct {
	GeneratedLine   int
	GeneratedColumn int
	SourceFile      string
	OriginalLine    int
	OriginalColumn  int
	// Name is the identifier this mapping unit primarily refers to
	// (e.g. the LHS of a `let x = ...` statement, or the callee of
	// a `foo()` expression). Empty when no name applies.
	Name string
}

type SourceMap struct {
	Version        int      `json:"version"`
	File           string   `json:"file"`
	SourceRoot     string   `json:"sourceRoot"`
	Sources        []string `json:"sources"`
	SourcesContent []string `json:"sourcesContent,omitempty"`
	Names          []string `json:"names"`
	Mappings       string   `json:"mappings"`
}

type SourceMapBuilder struct {
	outputFile      string
	sources         []string
	sourceIndexMap  map[string]int
	sourcesContent  map[string]string
	names           []string
	nameIndexMap    map[string]int
	mappings        []Mapping
	currentGenLine  int
	currentGenCol   int
	lastGenLine     int
	lastSourceIndex int
	lastOrigLine    int
	lastOrigCol     int
	lastNameIndex   int
}

func NewSourceMapBuilder(outputFile string) *SourceMapBuilder {
	return &SourceMapBuilder{
		outputFile:     outputFile,
		sources:        make([]string, 0),
		sourceIndexMap: make(map[string]int),
		sourcesContent: make(map[string]string),
		names:          make([]string, 0),
		nameIndexMap:   make(map[string]int),
		mappings:       make([]Mapping, 0),
		currentGenLine: 1,
		currentGenCol:  0,
		lastGenLine:    1,
	}
}

func (b *SourceMapBuilder) AddSourceContent(sourceFile string, content string) {
	b.sourcesContent[sourceFile] = content
}

func (b *SourceMapBuilder) getSourceIndex(sourceFile string) int {
	if idx, ok := b.sourceIndexMap[sourceFile]; ok {
		return idx
	}

	idx := len(b.sources)
	b.sources = append(b.sources, sourceFile)
	b.sourceIndexMap[sourceFile] = idx
	return idx
}

func (b *SourceMapBuilder) AddMapping(sourceFile string, origLine, origCol int) {
	b.AddMappingWithName(sourceFile, origLine, origCol, "")
}

// AddMappingWithName is AddMapping plus an optional identifier
// name. When non-empty, the name lands in the map's `names` array
// and each mapping segment referring to it gets the 5-field VLQ
// form. Chrome DevTools reads this to show Sova identifiers in
// the Locals panel instead of the mangled JS variable names.
func (b *SourceMapBuilder) AddMappingWithName(sourceFile string, origLine, origCol int, name string) {
	if sourceFile == "" {
		return
	}

	b.mappings = append(b.mappings, Mapping{
		GeneratedLine:   b.currentGenLine,
		GeneratedColumn: b.currentGenCol,
		SourceFile:      sourceFile,
		OriginalLine:    origLine,
		OriginalColumn:  origCol,
		Name:            name,
	})

	if name != "" {
		if _, ok := b.nameIndexMap[name]; !ok {
			b.nameIndexMap[name] = len(b.names)
			b.names = append(b.names, name)
		}
	}
}

func (b *SourceMapBuilder) AdvanceGeneratedPosition(generatedCode string) {
	for _, ch := range generatedCode {
		if ch == '\n' {
			b.currentGenLine++
			b.currentGenCol = 0
		} else {
			b.currentGenCol++
		}
	}
}

func (b *SourceMapBuilder) Build() *SourceMap {
	mappingsStr := b.encodeMappings()

	var sourcesContent []string
	if len(b.sourcesContent) > 0 {
		sourcesContent = make([]string, len(b.sources))
		for i, src := range b.sources {
			sourcesContent[i] = b.sourcesContent[src]
		}
	}

	// Names is always emitted even when empty so DevTools sees a
	// well-formed v3 doc; the JSON marshaller renders an empty
	// slice as `[]` which is what the spec asks for.
	names := b.names
	if names == nil {
		names = []string{}
	}

	return &SourceMap{
		Version:        3,
		File:           b.outputFile,
		SourceRoot:     "",
		Sources:        b.sources,
		SourcesContent: sourcesContent,
		Names:          names,
		Mappings:       mappingsStr,
	}
}

func (b *SourceMapBuilder) encodeMappings() string {
	if len(b.mappings) == 0 {
		return ""
	}

	var result strings.Builder
	lastGenCol := 0
	lastSourceIndex := 0
	lastOrigLine := 0
	lastOrigCol := 0
	lastNameIndex := 0

	currentLine := 1
	for _, m := range b.mappings {
		for currentLine < m.GeneratedLine {
			result.WriteByte(';')
			currentLine++
			lastGenCol = 0
		}

		if currentLine > 1 && result.Len() > 0 && result.String()[result.Len()-1] != ';' {
			result.WriteByte(',')
		}

		sourceIndex := b.getSourceIndex(m.SourceFile)

		result.WriteString(encodeVLQ(m.GeneratedColumn - lastGenCol))
		result.WriteString(encodeVLQ(sourceIndex - lastSourceIndex))
		result.WriteString(encodeVLQ(m.OriginalLine - 1 - lastOrigLine))
		result.WriteString(encodeVLQ(m.OriginalColumn - lastOrigCol))

		// Optional 5th VLQ field: name index. Only emitted when
		// the mapping carries a non-empty name — a segment with no
		// name stays at 4 fields, matching the source-map v3 spec.
		if m.Name != "" {
			nameIndex, ok := b.nameIndexMap[m.Name]
			if !ok {
				// Should not happen (AddMappingWithName registers
				// the name), but stay defensive: register on the
				// fly rather than dropping the mapping.
				nameIndex = len(b.names)
				b.nameIndexMap[m.Name] = nameIndex
				b.names = append(b.names, m.Name)
			}

			result.WriteString(encodeVLQ(nameIndex - lastNameIndex))
			lastNameIndex = nameIndex
		}

		lastGenCol = m.GeneratedColumn
		lastSourceIndex = sourceIndex
		lastOrigLine = m.OriginalLine - 1
		lastOrigCol = m.OriginalColumn
	}

	return result.String()
}

const vlqBase64 = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"

const (
	vlqBaseShift       = 5
	vlqBase            = 1 << vlqBaseShift
	vlqBaseMask        = vlqBase - 1
	vlqContinuationBit = vlqBase
)

func encodeVLQ(value int) string {
	var result strings.Builder

	var vlq int
	if value < 0 {
		vlq = ((-value) << 1) | 1
	} else {
		vlq = value << 1
	}

	for {
		digit := vlq & vlqBaseMask
		vlq >>= vlqBaseShift

		if vlq > 0 {
			digit |= vlqContinuationBit
		}

		result.WriteByte(vlqBase64[digit])

		if vlq == 0 {
			break
		}
	}

	return result.String()
}

func (sm *SourceMap) ToJSON() (string, error) {
	data, err := json.MarshalIndent(sm, "", "  ")
	if err != nil {
		return "", err
	}

	return string(data), nil
}
