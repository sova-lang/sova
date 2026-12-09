package passes_test

import (
	"strings"
	"testing"

	"sova/internal/diag"
	"sova/internal/services/compiler"
)

func diagnosticsWithCode(t *testing.T, files map[string]string, code diag.DiagnosticCode) []string {
	t.Helper()
	c := compiler.New()
	for name, src := range files {
		c.AddSource(name, src)
	}

	_ = c.Check()
	var out []string
	for _, d := range c.Diag.Diagnostics() {
		if d.DiagnosticCode == code {
			out = append(out, d.Msg)
		}
	}

	return out
}

func TestConstReassignmentIsReported(t *testing.T) {
	src := "package app\n\nconst limit = 3\n\nfunc pair(): (int, int) {\n    return 1, 2\n}\n\nfunc main() {\n    const local = 1\n    let other = 2\n    other = 3\n    local = 2\n    limit += 1\n    limit++\n    local, other = pair()\n    println(local + other + limit)\n}\n"
	errs := diagnosticsWithCode(t, map[string]string{"main.sova": src}, diag.ErrConstReassignment)
	if len(errs) != 4 {
		t.Fatalf("want 4 const reassignment errors, got %d: %q", len(errs), errs)
	}
}

func TestLetReassignmentIsAllowed(t *testing.T) {
	src := "package app\n\nfunc main() {\n    let counter = 1\n    counter = 2\n    counter++\n    println(counter)\n}\n"
	if errs := diagnosticsWithCode(t, map[string]string{"main.sova": src}, diag.ErrConstReassignment); len(errs) != 0 {
		t.Fatalf("unexpected const reassignment errors: %q", errs)
	}
}

func TestSharedFileMethodsMayUseBareFields(t *testing.T) {
	src := "package app on shared\n\ntype Counter {\n    count: int = 0\n\n    func bump(): int {\n        count = count + 1\n        return count\n    }\n}\n"
	if errs := diagnosticsWithCode(t, map[string]string{"shared.sova": src}, diag.ErrSharedReferencesBackendField); len(errs) != 0 {
		t.Fatalf("unexpected shared field errors in a shared file: %q", errs)
	}
}

func TestSharedMethodStillRejectsNonSharedBareField(t *testing.T) {
	src := "package app on backend\n\ntype Box {\n    shared label: string = \"b\"\n    secret: int = 1\n\n    shared func show(): string {\n        return label + (secret as string)\n    }\n}\n"
	errs := diagnosticsWithCode(t, map[string]string{"backend.sova": src}, diag.ErrSharedReferencesBackendField)
	if len(errs) != 1 || !strings.Contains(errs[0], "'secret'") {
		t.Fatalf("want exactly the non-shared secret field reported, got %q", errs)
	}
}

func TestUnknownAnnotationsAreReported(t *testing.T) {
	src := "package app on backend\n\n@reactiv\nlet counter = 1\n\ntype Row {\n    @structTag(\"json\", \"id\")\n    @bogus\n    id: int = 0\n}\n\nfunc tag(@cssClass name: string): string {\n    return name\n}\n"
	errs := diagnosticsWithCode(t, map[string]string{"main.sova": src}, diag.ErrUnknownAnnotation)
	if len(errs) != 2 || !strings.Contains(errs[0]+errs[1], "@reactiv'") || !strings.Contains(errs[0]+errs[1], "@bogus'") {
		t.Fatalf("want @reactiv and @bogus reported, got %q", errs)
	}
}

func TestSynthAnnotationsAreNotUnknown(t *testing.T) {
	synth := "package anno on synth\n\nsynth Key on field F {\n    emit on F {\n        @structTag(\"gorm\", \"primaryKey\")\n    }\n}\n"
	model := "package app on backend\n\nimport \"anno\"\n\ntype Row {\n    @Key\n    id: int = 0\n}\n"
	if errs := diagnosticsWithCode(t, map[string]string{"anno.sova": synth, "model.sova": model}, diag.ErrUnknownAnnotation); len(errs) != 0 {
		t.Fatalf("unexpected unknown annotation errors: %q", errs)
	}
}

func TestSynthOutsideSynthFileIsReported(t *testing.T) {
	src := "package app on backend\n\nsynth Key on field F {\n    emit on F {\n        @structTag(\"gorm\", \"primaryKey\")\n    }\n}\n"
	errs := diagnosticsWithCode(t, map[string]string{"main.sova": src}, diag.ErrSynthOutsideSynthFile)
	if len(errs) != 1 || !strings.Contains(errs[0], "'Key'") {
		t.Fatalf("want synth Key reported, got %q", errs)
	}
}

func TestReactiveConstIsReported(t *testing.T) {
	src := "package app on backend\n\n@reactive\nconst limit = 3\n\n@reactive wire const total: int = 1\n\n@reactive\nlet counter = 0\n\nfunc main() {\n    @reactive\n    const local = 1\n    println(local + limit + counter)\n}\n"
	errs := diagnosticsWithCode(t, map[string]string{"main.sova": src}, diag.ErrReactiveOnConst)
	if len(errs) != 3 {
		t.Fatalf("want 3 reactive const errors, got %d: %q", len(errs), errs)
	}
}

func TestSynthTrailingDefaultsMayBeOmitted(t *testing.T) {
	synth := "package anno on synth\n\nsynth Tag(key: string, value: string = \"v\") on field F {\n    emit on F {\n        @structTag(key, value)\n    }\n}\n"
	model := "package app on backend\n\nimport \"anno\"\n\ntype Row {\n    @Tag(\"json\")\n    a: int = 0\n    @Tag(\"json\", \"b\")\n    b: int = 0\n    @Tag()\n    c: int = 0\n    @Tag(\"x\", \"y\", \"z\")\n    d: int = 0\n}\n"
	errs := diagnosticsWithCode(t, map[string]string{"anno.sova": synth, "model.sova": model}, diag.ErrSynthArgCountMismatch)
	if len(errs) != 2 || !strings.Contains(errs[0]+errs[1], "expects 1 argument(s), got 0") || !strings.Contains(errs[0]+errs[1], "expects 2 argument(s), got 3") {
		t.Fatalf("want only the empty and the overlong call reported, got %q", errs)
	}
}

func TestUnknownTupleFieldIsReported(t *testing.T) {
	src := "package app\n\nfunc main() {\n    let a = 1\n    let p: (x: int, y: int) = (a, a)\n    println(p.z)\n}\n"
	errs := diagnosticsWithCode(t, map[string]string{"main.sova": src}, diag.ErrTypeNotIndexable)
	if len(errs) != 1 || !strings.Contains(errs[0], "no field 'z'") {
		t.Fatalf("want one unknown tuple field error, got %q", errs)
	}
}

func TestHintedCollectionLiteralElementsAreChecked(t *testing.T) {
	src := "package app\n\ntype Holder {\n    items: []int = []\n}\n\nfunc take(xs: []int): int {\n    return len(xs)\n}\n\nfunc give(): []int {\n    return [\"a\"]\n}\n\nfunc main() {\n    let xs: []int = [\"b\"]\n    let m: map<string, int> = {\"k\": \"c\"}\n    println(take([\"d\"]))\n    let h = new Holder()\n    h.items = [\"e\"]\n    let t: ([]int, int) = ([\"f\"], 1)\n    println(xs)\n    println(m)\n    println(t)\n}\n"
	errs := diagnosticsWithCode(t, map[string]string{"main.sova": src}, diag.ErrTypeMismatch)
	if len(errs) != 6 {
		t.Fatalf("want 6 element type mismatches, got %d: %q", len(errs), errs)
	}
}

func TestOptionCollectionLiteralsTypeCheck(t *testing.T) {
	src := "package app\n\ntype Holder {\n    items: []option<int> = [1, none]\n}\n\nfunc give(): []option<int> {\n    return [1, none]\n}\n\nfunc main() {\n    let h = new Holder()\n    h.items = [2, none]\n    let t: ([]option<int>, int) = ([3, none], 1)\n    let m: map<string, option<int> > = {\"a\": 1, \"b\": none}\n    println(give())\n    println(t)\n    println(m)\n}\n"
	if errs := diagnosticsWithCode(t, map[string]string{"main.sova": src}, diag.ErrTypeMismatch); len(errs) != 0 {
		t.Fatalf("unexpected type mismatches: %q", errs)
	}
}
