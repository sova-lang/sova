package lsp

import (
	"strings"
	"testing"
)

func TestFormattingEditsReproduceTarget(t *testing.T) {
	cases := []struct{ before, after string }{
		{"a\nb\nc\n", "a\nB\nc\n"},
		{"a\nb\nc\n", "a\nc\n"},
		{"a\nc\n", "a\nb\nc\n"},
		{"x\ny", "x\ny\n"},
		{"", "a\n"},
		{"a\n", ""},
		{"one\ntwo\nthree\nfour\nfive\n", "zero\none\nTWO\nthree\nfive\nsix\n"},
		{"ä😀\nb\n", "ä😀\nB\n"},
	}

	for _, tc := range cases {
		if got := applyEdits(tc.before, formattingEdits(tc.before, tc.after, nil)); got != tc.after {
			t.Errorf("%q -> %q: got %q", tc.before, tc.after, got)
		}
	}
}

func TestFormattingEditsAreMinimal(t *testing.T) {
	before := strings.Repeat("keep\n", 50) + "fix  me\n" + strings.Repeat("keep\n", 50)
	after := strings.Replace(before, "fix  me", "fix me", 1)
	edits := formattingEdits(before, after, nil)
	if len(edits) != 1 || edits[0].Range.Start.Line != 50 || edits[0].Range.End.Line != 51 {
		t.Fatalf("want one edit on line 50, got %+v", edits)
	}
}

func TestRangeFormattingKeepsOnlyOverlappingHunks(t *testing.T) {
	before := "a  =1\nkeep\nb  =2\n"
	after := "a = 1\nkeep\nb = 2\n"
	edits := formattingEdits(before, after, func(fromStart, fromEnd int) bool { return fromStart <= 2 && fromEnd-1 >= 2 })
	if got := applyEdits(before, edits); got != "a  =1\nkeep\nb = 2\n" {
		t.Fatalf("range formatting touched lines outside the range: %q", got)
	}
}
