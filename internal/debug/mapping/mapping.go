package mapping

type Position struct {
	File string

	Line int

	Column int
}

func (p Position) Valid() bool { return p.File != "" && p.Line > 0 }

type SymInfo struct {
	Original string

	Type string

	Scope int

	Kind string
}

type ScopeInfo struct {
	ID int

	Parent int

	Kind string

	File string

	StartLine int

	EndLine int
}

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
