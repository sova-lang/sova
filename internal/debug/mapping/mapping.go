// Package mapping is the target-agnostic bridge between Sova
// source positions and whatever concrete debug target the
// adapter is driving — JS in the browser, Go in a Delve-attached
// process, and eventually WASM.
//
// A Mapper is the whole surface the DAP adapter cares about.
// The frontend adapter constructs one from output.js.map plus
// output.js.sova-debug.json; the (future) backend adapter will
// construct one from output.go's //line pragmas plus
// output.go.sova-debug.json. Everything downstream — variable
// pretty-printing, expression evaluation, stack-frame
// translation — is target-independent because it goes through
// this interface.
package mapping

// Position is one file/line/column triple. Line is 1-based;
// column is 0-based to match Source Map v3 (and CDP) convention.
// The empty Position is the invalid one.
type Position struct {
	File string

	Line int

	Column int
}

// Valid reports whether the Position is populated enough to
// look up.
func (p Position) Valid() bool { return p.File != "" && p.Line > 0 }

// SymInfo is Sova-side metadata about one emitted identifier —
// its original Sova name plus its type name plus the scope it
// belongs to. Empty fields are semantically 'not resolved'.
type SymInfo struct {
	Original string

	Type string

	Scope int

	Kind string
}

// ScopeInfo describes one lexical scope. StartLine / EndLine
// bracket the source range the scope covers so callers can
// figure out 'which scope is the paused position inside of'.
type ScopeInfo struct {
	ID int

	Parent int

	Kind string

	File string

	StartLine int

	EndLine int
}

// Mapper is what an adapter holds. All lookups are cheap after
// construction — every implementation should build indices once
// and reuse them.
type Mapper interface {
	SovaToTarget(pos Position) (Position, bool)

	TargetToSova(pos Position) (Position, bool)

	ResolveSym(mangled string) (SymInfo, bool)

	FindMangled(original string, atFile string, atLine int) (string, bool)

	Scopes() []ScopeInfo

	Sources() []string

	TargetFileMarker() string

	ReactiveFields() []ReactiveFieldInfo
}

// ReactiveFieldInfo is one entry from the sidecar's Reactive
// list, exposed to debug adapters so they can render Phase-6
// "which reactive fields exist" surfaces.
type ReactiveFieldInfo struct {
	Owner string

	Field string

	Setter string

	Observer string
}

var (
	_ Mapper = (*JSMapper)(nil)
	_ Mapper = (*GoMapper)(nil)
)
