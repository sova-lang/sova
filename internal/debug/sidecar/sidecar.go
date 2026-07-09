// Package sidecar builds and serialises the Sova debug sidecar
// document — a JSON file emitted alongside output.js / output.go
// that carries the information a debugger needs but Source Map v3
// cannot express: Sova type shapes for pretty-printing, scope
// hierarchy for stepping, symbol kinds for the Variables panel,
// reactive-field metadata, and (in later phases) wire-call
// correlation data.
//
// The sidecar is a separate file (not a Source Map extension
// field) so bundlers that rewrite our source map — esbuild in
// particular — don't inadvertently strip it. See PLAN-debugger.md
// Phase 0.2 for the reasoning.
package sidecar

// SchemaVersion is bumped whenever a breaking change lands in the
// Doc shape. Debugger adapters read this field first and refuse to
// run against a version they don't understand.
const SchemaVersion = 1

// Doc is the whole sidecar payload for one compilation unit.
// Serialised as-is to output.sova-debug.json (or the .go
// counterpart at target=go).
type Doc struct {
	// Version is the SchemaVersion at emit time.
	Version int `json:"version"`

	// Sova is metadata about the compiler build that produced
	// this sidecar. Debug adapters can key logic off the version
	// (e.g. workarounds for older emits).
	Sova SovaInfo `json:"sova"`

	// Target names the codegen backend: "js" for output.js
	// consumers, "go" for output.go consumers. Kept as a plain
	// string so future backends (e.g. wasm) plug in without a
	// schema bump.
	Target string `json:"target"`

	// Sources is the list of Sova source files that contribute to
	// this compilation unit — a superset (or equal) of what the
	// Source Map's `sources` array carries.
	Sources []string `json:"sources"`

	// Syms is keyed by the emitted (mangled) identifier and
	// carries the original Sova name plus its type + scope + kind
	// info. This is what a debugger consults when it needs to
	// render `v__a3` back as `mySkill: []Skill`.
	Syms map[string]SymInfo `json:"syms"`

	// Scopes is a flat list; each entry carries its own ID + its
	// parent's ID. Root scopes have Parent == 0. The list is
	// sorted by ID so debug adapters can build the tree in a
	// single linear pass.
	Scopes []Scope `json:"scopes"`

	// Types is keyed by the qualified Sova type name
	// ("howtobeahelper/frontend/views.CharacterEditorView").
	// Only user-declared struct / enum / interface types appear
	// here; primitives and structural types (option<T>, []T,
	// map<K,V>) are described inline where they appear in Syms.
	Types map[string]TypeInfo `json:"types"`

	// Reactive is a per-owner list of reactive fields. Populated
	// so Phase 6's "break when X changes" feature can install
	// observers without re-parsing the source.
	Reactive []ReactiveField `json:"reactive,omitempty"`

	// WireCalls records each frontend-visible wire callable and
	// the HTTP surface the backend serves it on. Populated later
	// in Phase 5 (wire-boundary correlation).
	WireCalls []WireCall `json:"wireCalls,omitempty"`
}

// SovaInfo carries compile-time metadata about the compiler.
type SovaInfo struct {
	Version string `json:"version,omitempty"`
	Commit  string `json:"commit,omitempty"`
}

// SymKind is the small enum that classifies a symbol so the debug
// adapter can decide which DAP scope group ("Locals" vs "Fields"
// vs "This" vs "Globals") to render it under.
type SymKind string

const (
	SymKindLocal   SymKind = "local"
	SymKindParam   SymKind = "param"
	SymKindField   SymKind = "field"
	SymKindFunc    SymKind = "func"
	SymKindType    SymKind = "type"
	SymKindPackage SymKind = "package"
	SymKindGlobal  SymKind = "global"
	SymKindMethod  SymKind = "method"
	SymKindImport  SymKind = "import"
	SymKindOther   SymKind = "other"
)

// SymInfo is the payload a debug adapter needs to render one
// identifier's value with Sova-side context.
type SymInfo struct {
	// Original is the Sova identifier as the developer wrote it.
	Original string `json:"original"`

	// Kind classifies the symbol; see SymKind.
	Kind SymKind `json:"kind"`

	// Type is the Sova-side type name in fully-qualified form,
	// e.g. "howtobeahelper/shared.Character" or
	// "map<string, shared.Skill>". Empty when the type is not
	// resolvable (extern types with no shape info, primitives
	// carrying no context).
	Type string `json:"type,omitempty"`

	// Scope is the enclosing scope's ID (see Doc.Scopes). Zero
	// when the symbol is at the compilation-unit's root scope.
	Scope int `json:"scope,omitempty"`

	// File is the source the symbol was declared in.
	File string `json:"file,omitempty"`

	// Line is the 1-based declaration line in File.
	Line int `json:"line,omitempty"`

	// Column is the 0-based declaration column in File.
	Column int `json:"column,omitempty"`
}

// Scope is one lexical scope entry. Kind distinguishes function
// bodies from bare blocks from class bodies etc. — DAP adapters
// use it to pick the DAP "scope name" (Locals vs Block vs Fields).
type Scope struct {
	ID     int       `json:"id"`
	Parent int       `json:"parent,omitempty"`
	Kind   ScopeKind `json:"kind"`
	File   string    `json:"file,omitempty"`

	// StartLine / EndLine describe the source range the scope
	// covers, so the adapter can decide "which scope am I paused
	// in?" from a source position.
	StartLine int `json:"startLine,omitempty"`
	EndLine   int `json:"endLine,omitempty"`
}

// ScopeKind names the syntactic scope shape.
type ScopeKind string

const (
	ScopeKindRoot     ScopeKind = "root"
	ScopeKindPackage  ScopeKind = "package"
	ScopeKindFile     ScopeKind = "file"
	ScopeKindFunc     ScopeKind = "func"
	ScopeKindMethod   ScopeKind = "method"
	ScopeKindCtor     ScopeKind = "ctor"
	ScopeKindBlock    ScopeKind = "block"
	ScopeKindTypeDecl ScopeKind = "typeDecl"
	ScopeKindEnumDecl ScopeKind = "enumDecl"
	ScopeKindIfacDecl ScopeKind = "ifaceDecl"
	ScopeKindFor      ScopeKind = "for"
	ScopeKindWhile    ScopeKind = "while"
	ScopeKindOther    ScopeKind = "other"
)

// TypeKind is the top-level classifier for TypeInfo.
type TypeKind string

const (
	TypeKindStruct    TypeKind = "struct"
	TypeKindEnum      TypeKind = "enum"
	TypeKindInterface TypeKind = "interface"
)

// TypeInfo describes one user-declared Sova type. Structural
// types (options, slices, maps, tuples, primitives) are described
// inline in SymInfo.Type and don't get their own TypeInfo entry.
type TypeInfo struct {
	Kind TypeKind `json:"kind"`

	// Name is the un-qualified type name (e.g. "Character").
	// The qualified form ("howtobeahelper/shared.Character") is
	// the key in Doc.Types.
	Name string `json:"name"`

	// Package is the package path the type is declared in.
	Package string `json:"package"`

	// File / Line locate the declaration.
	File string `json:"file,omitempty"`
	Line int    `json:"line,omitempty"`

	// Fields lists struct fields (empty for interfaces / enums).
	Fields []FieldInfo `json:"fields,omitempty"`

	// Cases lists enum cases (empty for structs / interfaces).
	Cases []CaseInfo `json:"cases,omitempty"`

	// Methods lists method signatures for structs and interfaces.
	Methods []MethodInfo `json:"methods,omitempty"`

	// Implements lists interface types (qualified names) the
	// struct declares it satisfies. Empty for interfaces / enums.
	Implements []string `json:"implements,omitempty"`
}

// FieldInfo is one struct field's public metadata.
type FieldInfo struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Private  bool   `json:"private,omitempty"`
	Reactive bool   `json:"reactive,omitempty"`
}

// CaseInfo is one enum case; Fields carries the associated-value
// shape for cases that have one (empty slice for value-less
// cases).
type CaseInfo struct {
	Name   string      `json:"name"`
	Fields []FieldInfo `json:"fields,omitempty"`
}

// MethodInfo is one struct/interface method.
type MethodInfo struct {
	Name    string      `json:"name"`
	Params  []FieldInfo `json:"params,omitempty"`
	Returns string      `json:"returns,omitempty"`
	Private bool        `json:"private,omitempty"`
}

// ReactiveField is one @reactive field on a struct — recorded
// separately so debuggers can enumerate them without walking the
// full Types map.
type ReactiveField struct {
	Owner    string `json:"owner"`
	Field    string `json:"field"`
	Setter   string `json:"setter"`
	Observer string `json:"observer"`
}

// WireCall describes one wire callable — populated later in
// Phase 5 for wire-boundary correlation. Kept in the schema now
// so downstream tools that pin the schema version don't break
// when we start populating it.
type WireCall struct {
	// ClientFn is the qualified Sova identifier the frontend
	// invokes.
	ClientFn string `json:"clientFn"`
	// ServerPath is the HTTP path the backend serves.
	ServerPath string `json:"serverPath"`
	// Method is the HTTP method ("GET", "POST", ...).
	Method string `json:"method,omitempty"`
	// Transport is empty for typed wires, "raw" for raw wires.
	Transport string `json:"transport,omitempty"`
}
