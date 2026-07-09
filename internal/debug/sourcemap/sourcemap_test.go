package sourcemap

import (
	"strings"
	"testing"

	"sova/internal/codegen/javascript/jsgen"
)

// referenceEncodeVLQ is a copy of the jsgen VLQ encoder so this test
// can exercise DecodeVLQ against every value the emitter could
// possibly write. If the two implementations drift apart, the round
// trip fails and the test flags the exact value.
func referenceEncodeVLQ(value int) string {
	var vlq int
	if value < 0 {
		vlq = ((-value) << 1) | 1
	} else {
		vlq = value << 1
	}

	var result strings.Builder
	for {
		digit := vlq & vlqBaseMask
		vlq >>= vlqBaseShift

		if vlq > 0 {
			digit |= vlqContinuationBit
		}

		result.WriteByte(vlqAlphabet[digit])
		if vlq == 0 {
			break
		}
	}

	return result.String()
}

func TestVLQRoundTrip(t *testing.T) {
	cases := []int{
		0, 1, -1, 2, -2, 15, -15, 16, -16, 31, -31, 32, -32,
		100, -100, 1023, -1023, 1024, -1024,
		1 << 15, -(1 << 15), 1 << 20, -(1 << 20),
	}

	for _, v := range cases {
		encoded := referenceEncodeVLQ(v)
		decoded, tail, err := DecodeVLQ(encoded)
		if err != nil {
			t.Errorf("DecodeVLQ(%q) [value %d]: %v", encoded, v, err)
			continue
		}

		if tail != "" {
			t.Errorf("DecodeVLQ(%q) [value %d]: %q leftover", encoded, v, tail)
		}

		if decoded != v {
			t.Errorf("round-trip: encoded %d -> %q -> decoded %d", v, encoded, decoded)
		}
	}
}

func TestDecodeVLQRejectsInvalid(t *testing.T) {
	if _, _, err := DecodeVLQ("!"); err == nil {
		t.Errorf("expected error on non-alphabet char")
	}

	// Continuation bit set but no next char — unterminated.
	if _, _, err := DecodeVLQ("g"); err == nil {
		t.Errorf("expected error on unterminated continuation")
	}
}

// TestParseAgainstJsgen builds a Source Map via the emitter,
// serialises it, parses it back, and verifies both mapping tables
// resolve the same way in both directions.
func TestParseAgainstJsgen(t *testing.T) {
	b := jsgen.NewSourceMapBuilder("output.js")
	b.AddSourceContent("src/a.sova", "let a = 1\n")
	b.AddSourceContent("src/b.sova", "let b = 2\n")

	// Three top-level statements across two source files.
	b.AddMapping("src/a.sova", 1, 0)
	b.AdvanceGeneratedPosition("var a=1;\n")
	b.AddMapping("src/a.sova", 3, 4)
	b.AdvanceGeneratedPosition("var c=3;\n")
	b.AddMapping("src/b.sova", 1, 0)
	b.AdvanceGeneratedPosition("var b=2;\n")

	raw, err := b.Build().ToJSON()
	if err != nil {
		t.Fatalf("encode: %v", err)
	}

	parsed, err := Parse([]byte(raw))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}

	if len(parsed.Segments) != 3 {
		t.Fatalf("expected 3 segments, got %d", len(parsed.Segments))
	}

	want := []Segment{
		{GeneratedLine: 1, GeneratedColumn: 0, HasSource: true, Source: "src/a.sova", OriginalLine: 1, OriginalColumn: 0},
		{GeneratedLine: 2, GeneratedColumn: 0, HasSource: true, Source: "src/a.sova", OriginalLine: 3, OriginalColumn: 4},
		{GeneratedLine: 3, GeneratedColumn: 0, HasSource: true, Source: "src/b.sova", OriginalLine: 1, OriginalColumn: 0},
	}

	for i, w := range want {
		got := parsed.Segments[i]
		if got != w {
			t.Errorf("segment %d: got %+v want %+v", i, got, w)
		}
	}

	// Sources-content stored?
	content, ok := parsed.SourcesContentFor("src/a.sova")
	if !ok || content != "let a = 1\n" {
		t.Errorf("sources content lookup: got %q ok=%v", content, ok)
	}

	// Query index — both directions.
	idx := NewIndex(parsed)
	gen, ok := idx.GeneratedPositionFor(Position{File: "src/a.sova", Line: 3, Column: 4})
	if !ok || gen.Line != 2 || gen.Column != 0 {
		t.Errorf("forward: got (%d,%d) ok=%v; want (2,0) ok=true", gen.Line, gen.Column, ok)
	}

	orig, ok := idx.OriginalPositionFor(Position{File: "output.js", Line: 3, Column: 0})
	if !ok || orig.File != "src/b.sova" || orig.Line != 1 || orig.Column != 0 {
		t.Errorf("reverse: got %+v ok=%v; want b.sova(1,0)", orig, ok)
	}
}

// TestParseNamedSegments round-trips a builder-emitted source map
// that carries `names` — verifying both the 5-field VLQ encoding
// on the write side and the parser's decoding on the read side.
func TestParseNamedSegments(t *testing.T) {
	b := jsgen.NewSourceMapBuilder("output.js")
	b.AddMappingWithName("src/a.sova", 1, 0, "userSkill")
	b.AdvanceGeneratedPosition("let v__a=1;\n")
	b.AddMappingWithName("src/a.sova", 2, 0, "userInventory")
	b.AdvanceGeneratedPosition("let v__b=2;\n")
	// A third mapping without a name — must stay 4-field.
	b.AddMapping("src/a.sova", 3, 0)
	b.AdvanceGeneratedPosition("let c=3;\n")

	raw, err := b.Build().ToJSON()
	if err != nil {
		t.Fatalf("encode: %v", err)
	}

	parsed, err := Parse([]byte(raw))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}

	if len(parsed.Names) != 2 {
		t.Fatalf("expected 2 names, got %d: %v", len(parsed.Names), parsed.Names)
	}

	if parsed.Names[0] != "userSkill" || parsed.Names[1] != "userInventory" {
		t.Errorf("names: got %v want [userSkill userInventory]", parsed.Names)
	}

	if len(parsed.Segments) != 3 {
		t.Fatalf("expected 3 segments, got %d", len(parsed.Segments))
	}

	if !parsed.Segments[0].HasName || parsed.Segments[0].Name != "userSkill" {
		t.Errorf("segment 0: hasName=%v name=%q want (true, userSkill)", parsed.Segments[0].HasName, parsed.Segments[0].Name)
	}

	if !parsed.Segments[1].HasName || parsed.Segments[1].Name != "userInventory" {
		t.Errorf("segment 1: hasName=%v name=%q want (true, userInventory)", parsed.Segments[1].HasName, parsed.Segments[1].Name)
	}

	if parsed.Segments[2].HasName {
		t.Errorf("segment 2 should have no name; got %q", parsed.Segments[2].Name)
	}
}

func TestQueryReturnsLastMappingAtOrBeforePosition(t *testing.T) {
	sm := &SourceMap{
		File:    "out.js",
		Sources: []string{"a.sova"},
		Segments: []Segment{
			{GeneratedLine: 1, GeneratedColumn: 0, HasSource: true, Source: "a.sova", OriginalLine: 10, OriginalColumn: 0},
			{GeneratedLine: 1, GeneratedColumn: 20, HasSource: true, Source: "a.sova", OriginalLine: 10, OriginalColumn: 8},
			{GeneratedLine: 5, GeneratedColumn: 0, HasSource: true, Source: "a.sova", OriginalLine: 25, OriginalColumn: 0},
		},
	}

	idx := NewIndex(sm)

	// Query between two mapping units on the same line — should
	// snap back to the earlier one.
	orig, ok := idx.OriginalPositionFor(Position{File: "out.js", Line: 1, Column: 15})
	if !ok || orig.Line != 10 || orig.Column != 0 {
		t.Errorf("mid-line snap: got %+v ok=%v; want (10,0)", orig, ok)
	}

	// Query at the boundary of the second unit — should snap to it.
	orig, ok = idx.OriginalPositionFor(Position{File: "out.js", Line: 1, Column: 20})
	if !ok || orig.Column != 8 {
		t.Errorf("boundary: got %+v ok=%v; want col 8", orig, ok)
	}
}
