package sidecar

import (
	"testing"

	"sova/internal/ir"
)

// TestBuildEmptyInput verifies Build tolerates the minimum-shape
// input (empty packages / no types / no names) and produces a
// well-formed but empty doc.
func TestBuildEmptyInput(t *testing.T) {
	doc := Build(BuildInput{Target: "js"})

	if doc == nil {
		t.Fatalf("Build returned nil")
	}

	if doc.Version != SchemaVersion {
		t.Errorf("version = %d, want %d", doc.Version, SchemaVersion)
	}

	if doc.Target != "js" {
		t.Errorf("target = %q, want js", doc.Target)
	}

	if doc.Syms == nil || doc.Types == nil {
		t.Errorf("Syms/Types must be non-nil (was %v/%v)", doc.Syms, doc.Types)
	}
}

// TestBuildCapturesStructAndReactive exercises the walk over one
// package with one struct type, one @reactive field, one plain
// field, and one method. The resulting doc must contain type
// info, a scope entry for the struct's declaration scope, and a
// reactive-field row.
func TestBuildCapturesStructAndReactive(t *testing.T) {
	tt := ir.NewTypeTable(ir.NewIdAlloc())

	stringTyp := tt.PrimString()
	intTyp := tt.PrimInt()
	noneTyp := tt.TypNone()

	fields := []ir.StructFieldInfo{
		{Name: "id", Type: stringTyp},
		{Name: "count", Type: intTyp, IsReactive: true},
	}

	structTyp := tt.StructOf("myapp/foo", "Widget", fields)
	structTy, _ := tt.GetByID(structTyp)
	structTy.Struct.Fields = fields

	methodFuncTyp := tt.FuncOf(nil, noneTyp)
	structTy.Struct.Methods = []ir.StructMethodInfo{
		{Name: "reset", FuncTyp: methodFuncTyp},
	}

	doc := Build(BuildInput{
		Types:  tt,
		Target: "js",
	})

	widget, ok := doc.Types["myapp/foo.Widget"]
	if !ok {
		t.Fatalf("Widget not in Types: %+v", doc.Types)
	}

	if widget.Kind != TypeKindStruct {
		t.Errorf("Widget.Kind = %q, want struct", widget.Kind)
	}

	if len(widget.Fields) != 2 {
		t.Fatalf("Widget.Fields = %d, want 2", len(widget.Fields))
	}

	if widget.Fields[0].Type != "string" {
		t.Errorf("Widget.Fields[0].Type = %q, want string", widget.Fields[0].Type)
	}

	if !widget.Fields[1].Reactive {
		t.Errorf("Widget.Fields[1] should be reactive")
	}

	if len(widget.Methods) != 1 || widget.Methods[0].Name != "reset" {
		t.Errorf("Widget.Methods = %+v, want [reset]", widget.Methods)
	}

	if len(doc.Reactive) != 1 {
		t.Fatalf("Reactive = %d entries, want 1", len(doc.Reactive))
	}

	r := doc.Reactive[0]
	if r.Owner != "myapp/foo.Widget" || r.Field != "count" || r.Setter != "setCount" || r.Observer != "observeCount" {
		t.Errorf("Reactive entry unexpected: %+v", r)
	}
}

// TestDocJSONRoundTrip ensures a Doc survives ToJSON → Parse
// intact. This is what the debug adapter does on the far side —
// if fields don't survive the round-trip we lose them silently.
func TestDocJSONRoundTrip(t *testing.T) {
	doc := &Doc{
		Version: SchemaVersion,
		Target:  "js",
		Sova:    SovaInfo{Version: "0.1.2"},
		Sources: []string{"a.sova", "b.sova"},
		Syms: map[string]SymInfo{
			"v__a3": {Original: "self", Kind: SymKindLocal, Type: "myapp.Foo", Scope: 4},
		},
		Scopes: []Scope{{ID: 1, Kind: ScopeKindPackage}, {ID: 4, Parent: 1, Kind: ScopeKindFunc}},
		Types: map[string]TypeInfo{
			"myapp.Foo": {Kind: TypeKindStruct, Name: "Foo", Package: "myapp"},
		},
		Reactive: []ReactiveField{
			{Owner: "myapp.Foo", Field: "count", Setter: "setCount", Observer: "observeCount"},
		},
	}

	raw, err := doc.ToJSON()
	if err != nil {
		t.Fatalf("ToJSON: %v", err)
	}

	back, err := Parse(raw)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	if back.Version != doc.Version {
		t.Errorf("version drift")
	}

	if back.Target != doc.Target {
		t.Errorf("target drift")
	}

	if back.Sources[0] != "a.sova" || back.Sources[1] != "b.sova" {
		t.Errorf("sources drift: %+v", back.Sources)
	}

	if back.Syms["v__a3"].Original != "self" {
		t.Errorf("sym drift")
	}

	if back.Reactive[0].Setter != "setCount" {
		t.Errorf("reactive drift")
	}
}
