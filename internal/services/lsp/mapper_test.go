package lsp

import (
	"testing"

	"go.lsp.dev/protocol"

	"sova/internal/diag"
)

func TestMapperRoundTripsUTF16(t *testing.T) {
	src := "let a = 1\nlet ä = \"😀x\"\r\nend"
	m := NewMapper(src)

	cases := []struct {
		offset int
		pos    protocol.Position
	}{
		{0, protocol.Position{Line: 0, Character: 0}},
		{10, protocol.Position{Line: 1, Character: 0}},
		{14, protocol.Position{Line: 1, Character: 4}},
		{16, protocol.Position{Line: 1, Character: 5}},
		{20, protocol.Position{Line: 1, Character: 9}},
		{24, protocol.Position{Line: 1, Character: 11}},
		{28, protocol.Position{Line: 2, Character: 0}},
	}

	for _, tc := range cases {
		if got := m.OffsetPosition(tc.offset); got != tc.pos {
			t.Errorf("OffsetPosition(%d) = %+v, want %+v", tc.offset, got, tc.pos)
		}

		if got := m.PositionOffset(tc.pos); got != tc.offset {
			t.Errorf("PositionOffset(%+v) = %d, want %d", tc.pos, got, tc.offset)
		}
	}
}

func TestMapperClampsPastLineEnd(t *testing.T) {
	m := NewMapper("ab\r\ncd")
	if got := m.PositionOffset(protocol.Position{Line: 0, Character: 99}); got != 2 {
		t.Fatalf("want clamp to before CR (2), got %d", got)
	}

	if got := m.PositionOffset(protocol.Position{Line: 9, Character: 0}); got != 6 {
		t.Fatalf("want clamp to EOF (6), got %d", got)
	}
}

func TestMapperConvertsRuneSpans(t *testing.T) {
	m := NewMapper("x\nlet 😀ä = 1\n")
	span := diag.TextSpan{StartLn: 2, StartCol: 5, EndLn: 2, EndCol: 7}
	got := m.SpanRange(span)
	want := protocol.Range{
		Start: protocol.Position{Line: 1, Character: 4},
		End:   protocol.Position{Line: 1, Character: 7},
	}

	if got != want {
		t.Fatalf("SpanRange = %+v, want %+v", got, want)
	}

	if col := m.RuneColumn(protocol.Position{Line: 1, Character: 6}); col != 5 {
		t.Fatalf("RuneColumn = %d, want 5", col)
	}
}
