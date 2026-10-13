package lsp

import (
	"unicode/utf8"

	"go.lsp.dev/protocol"

	"sova/internal/diag"
)

type Mapper struct {
	content    string
	lineStarts []int
}

func NewMapper(content string) *Mapper {
	starts := []int{0}
	for i := 0; i < len(content); i++ {
		if content[i] == '\n' {
			starts = append(starts, i+1)
		}
	}

	return &Mapper{content: content, lineStarts: starts}
}

func (m *Mapper) lineBounds(line int) (int, int, bool) {
	if line < 0 || line >= len(m.lineStarts) {
		return 0, 0, false
	}

	start := m.lineStarts[line]
	end := len(m.content)
	if line+1 < len(m.lineStarts) {
		end = m.lineStarts[line+1] - 1
	}

	if end > start && m.content[end-1] == '\r' {
		end--
	}

	return start, end, true
}

func (m *Mapper) OffsetPosition(offset int) protocol.Position {
	if offset < 0 {
		offset = 0
	}

	if offset > len(m.content) {
		offset = len(m.content)
	}

	line := 0
	low, high := 0, len(m.lineStarts)-1
	for low <= high {
		mid := (low + high) / 2
		if m.lineStarts[mid] <= offset {
			line = mid
			low = mid + 1
		} else {
			high = mid - 1
		}
	}

	start, end, _ := m.lineBounds(line)
	if offset > end {
		offset = end
	}

	return protocol.Position{Line: uint32(line), Character: utf16Len(m.content[start:offset])}
}

func (m *Mapper) PositionOffset(pos protocol.Position) int {
	start, end, ok := m.lineBounds(int(pos.Line))
	if !ok {
		return len(m.content)
	}

	units := uint32(0)
	for offset := start; offset < end; {
		if units >= pos.Character {
			return offset
		}

		r, size := utf8.DecodeRuneInString(m.content[offset:end])
		units += runeUTF16Len(r)
		offset += size
	}

	return end
}

func (m *Mapper) RuneColumn(pos protocol.Position) int {
	start, _, ok := m.lineBounds(int(pos.Line))
	if !ok {
		return int(pos.Character)
	}

	return utf8.RuneCountInString(m.content[start:m.PositionOffset(pos)])
}

func (m *Mapper) runeColumnUTF16(line, runeColumn int) uint32 {
	start, end, ok := m.lineBounds(line)
	if !ok {
		return uint32(runeColumn)
	}

	units := uint32(0)
	offset := start
	for i := 0; i < runeColumn; i++ {
		if offset >= end {
			units += uint32(runeColumn - i)
			break
		}

		r, size := utf8.DecodeRuneInString(m.content[offset:end])
		units += runeUTF16Len(r)
		offset += size
	}

	return units
}

func (m *Mapper) SpanRange(span diag.TextSpan) protocol.Range {
	return protocol.Range{
		Start: m.spanPosition(span.StartLn, span.StartCol),
		End:   m.spanPosition(span.EndLn, span.EndCol),
	}
}

func (m *Mapper) spanPosition(line, column int) protocol.Position {
	if line <= 0 {
		return protocol.Position{}
	}

	if column <= 0 {
		column = 1
	}

	return protocol.Position{Line: uint32(line - 1), Character: m.runeColumnUTF16(line-1, column-1)}
}

func utf16Len(s string) uint32 {
	units := uint32(0)
	for _, r := range s {
		units += runeUTF16Len(r)
	}

	return units
}

func runeUTF16Len(r rune) uint32 {
	if r >= 0x10000 {
		return 2
	}

	return 1
}
