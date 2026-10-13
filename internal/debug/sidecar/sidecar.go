package sidecar

const SchemaVersion = 1

type Doc struct {
	Version int `json:"version"`

	Sova SovaInfo `json:"sova"`

	Target string `json:"target"`

	Sources []string `json:"sources"`

	Syms map[string]SymInfo `json:"syms"`

	Scopes []Scope `json:"scopes"`

	Types map[string]TypeInfo `json:"types"`

	Reactive []ReactiveField `json:"reactive,omitempty"`

	WireCalls []WireCall `json:"wireCalls,omitempty"`
}

type SovaInfo struct {
	Version string `json:"version,omitempty"`
	Commit  string `json:"commit,omitempty"`
}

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

type SymInfo struct {
	Original string `json:"original"`

	Kind SymKind `json:"kind"`

	Type string `json:"type,omitempty"`

	Scope int `json:"scope,omitempty"`

	File string `json:"file,omitempty"`

	Line int `json:"line,omitempty"`

	Column int `json:"column,omitempty"`
}

type Scope struct {
	ID     int       `json:"id"`
	Parent int       `json:"parent,omitempty"`
	Kind   ScopeKind `json:"kind"`
	File   string    `json:"file,omitempty"`

	StartLine int `json:"startLine,omitempty"`
	EndLine   int `json:"endLine,omitempty"`
}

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

type TypeKind string

const (
	TypeKindStruct    TypeKind = "struct"
	TypeKindEnum      TypeKind = "enum"
	TypeKindInterface TypeKind = "interface"
)

type TypeInfo struct {
	Kind TypeKind `json:"kind"`

	Name string `json:"name"`

	Package string `json:"package"`

	File string `json:"file,omitempty"`
	Line int    `json:"line,omitempty"`

	Fields []FieldInfo `json:"fields,omitempty"`

	Cases []CaseInfo `json:"cases,omitempty"`

	Methods []MethodInfo `json:"methods,omitempty"`

	Implements []string `json:"implements,omitempty"`
}

type FieldInfo struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Private  bool   `json:"private,omitempty"`
	Reactive bool   `json:"reactive,omitempty"`
}

type CaseInfo struct {
	Name   string      `json:"name"`
	Fields []FieldInfo `json:"fields,omitempty"`
}

type MethodInfo struct {
	Name    string      `json:"name"`
	Params  []FieldInfo `json:"params,omitempty"`
	Returns string      `json:"returns,omitempty"`
	Private bool        `json:"private,omitempty"`
}

type ReactiveField struct {
	Owner    string `json:"owner"`
	Field    string `json:"field"`
	Setter   string `json:"setter"`
	Observer string `json:"observer"`
}

type WireCall struct {
	ClientFn   string `json:"clientFn"`
	ServerPath string `json:"serverPath"`
	Method     string `json:"method,omitempty"`
	Transport  string `json:"transport,omitempty"`
}
