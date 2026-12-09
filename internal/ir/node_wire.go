package ir

import "sova/internal/diag"

type WireGroupStmt struct {
	node
	Wire  *WireSpec
	Stmts []Stmt
}

func (*WireGroupStmt) stmtNode() {}

type WireRulesetStmt struct {
	node
	Name    string
	Options map[string]WireOptValue
}

func (*WireRulesetStmt) stmtNode() {}

type WireSpec struct {
	Method        string
	Path          string
	PathArgs      []string
	Options       map[string]WireOptValue
	RequireAuthN  bool
	RequiredRoles []string
	RequireAllOf  bool
	Ruleset       string
	GroupRulesets []string
	Transport     string
	UsesSession   bool
}

type WireOptValue struct {
	Str      string
	Int      int64
	Bool     bool
	Strs     []string
	AllOf    bool
	Kind     WireOptValueKind
	Span     diag.TextSpan
	NameSpan diag.TextSpan
}

type WireOptValueKind int

const (
	WireOptUnknown WireOptValueKind = iota
	WireOptString
	WireOptInt
	WireOptBool
	WireOptStringArray
	WireOptRoleSet
)
