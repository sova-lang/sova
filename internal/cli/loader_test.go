package cli

import "testing"

func TestDependencySourcesLeaveOutTestFiles(t *testing.T) {
	files := []sourceFile{
		{RelPath: "src/elements.sova", Content: "package strix/dom on frontend\n\nfunc render() {}\n"},
		{RelPath: "src/elements.test.sova", Content: "package strix/dom on test\n\ntest \"renders\" {}\n"},
		{RelPath: "src/checks.sova", Content: "// suffix is only a convention\npackage strix/dom on test\n"},
		{RelPath: "src/contest.test.sova", Content: "package strix/contest on shared\n\nconst note: string = \"runs on test days\"\n"},
	}

	kept := withoutTestFiles(files)
	if len(kept) != 2 {
		t.Fatalf("expected the two sources that are not on the test side, got %d: %v", len(kept), kept)
	}

	if kept[0].RelPath != "src/elements.sova" || kept[1].RelPath != "src/contest.test.sova" {
		t.Fatalf("unexpected sources kept: %v", kept)
	}
}
