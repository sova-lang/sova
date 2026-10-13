package lsp

import (
	"strings"

	"go.lsp.dev/protocol"
)

type lineHunk struct {
	fromStart, fromEnd int
	toStart, toEnd     int
}

const maxDiffCells = 4_000_000

func diffLines(a, b []string) []lineHunk {
	prefix := 0
	for prefix < len(a) && prefix < len(b) && a[prefix] == b[prefix] {
		prefix++
	}

	suffix := 0
	for suffix < len(a)-prefix && suffix < len(b)-prefix && a[len(a)-1-suffix] == b[len(b)-1-suffix] {
		suffix++
	}

	midA := a[prefix : len(a)-suffix]
	midB := b[prefix : len(b)-suffix]
	if len(midA) == 0 && len(midB) == 0 {
		return nil
	}

	if len(midA)*len(midB) > maxDiffCells || len(midA) == 0 || len(midB) == 0 {
		return []lineHunk{{prefix, prefix + len(midA), prefix, prefix + len(midB)}}
	}

	n, m := len(midA), len(midB)
	lcs := make([][]int32, n+1)
	for i := range lcs {
		lcs[i] = make([]int32, m+1)
	}

	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if midA[i] == midB[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else if lcs[i+1][j] >= lcs[i][j+1] {
				lcs[i][j] = lcs[i+1][j]
			} else {
				lcs[i][j] = lcs[i][j+1]
			}
		}
	}

	var hunks []lineHunk
	i, j := 0, 0
	open := false
	var current lineHunk
	flush := func() {
		if open {
			current.fromEnd = prefix + i
			current.toEnd = prefix + j
			hunks = append(hunks, current)
			open = false
		}
	}

	start := func() {
		if !open {
			current = lineHunk{fromStart: prefix + i, toStart: prefix + j}
			open = true
		}
	}

	for i < n || j < m {
		switch {
		case i < n && j < m && midA[i] == midB[j]:
			flush()
			i++
			j++
		case j < m && (i == n || lcs[i][j+1] >= lcs[i+1][j]):
			start()
			j++
		default:
			start()
			i++
		}
	}

	flush()
	return hunks
}

func splitKeepNewlines(s string) []string {
	if s == "" {
		return nil
	}

	return strings.SplitAfter(s, "\n")
}

func formattingEdits(original, formatted string, keep func(fromStart, fromEnd int) bool) []protocol.TextEdit {
	a, b := splitKeepNewlines(original), splitKeepNewlines(formatted)
	if len(a) > 0 && a[len(a)-1] == "" {
		a = a[:len(a)-1]
	}

	if len(b) > 0 && b[len(b)-1] == "" {
		b = b[:len(b)-1]
	}

	offsets := make([]int, len(a)+1)
	for i, line := range a {
		offsets[i+1] = offsets[i] + len(line)
	}

	m := NewMapper(original)
	var edits []protocol.TextEdit
	for _, h := range diffLines(a, b) {
		if keep != nil && !keep(h.fromStart, h.fromEnd) {
			continue
		}

		edits = append(edits, protocol.TextEdit{
			Range: protocol.Range{
				Start: m.OffsetPosition(offsets[h.fromStart]),
				End:   m.OffsetPosition(offsets[h.fromEnd]),
			},
			NewText: strings.Join(b[h.toStart:h.toEnd], ""),
		})
	}

	return edits
}
