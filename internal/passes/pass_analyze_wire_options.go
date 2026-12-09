package passes

import (
	"sort"
	"strings"

	"sova/internal/diag"
	"sova/internal/ir"
)

type wireOptionRule struct {
	kinds       []ir.WireOptValueKind
	description string
}

var wireOptionRules = map[string]wireOptionRule{
	"authn":     {kinds: []ir.WireOptValueKind{ir.WireOptBool}, description: "a bool literal (`true` or `false`)"},
	"authz":     {kinds: []ir.WireOptValueKind{ir.WireOptStringArray, ir.WireOptRoleSet}, description: "an array of role string literals (`[\"a\", \"b\"]`), `{ all: [...] }` or `{ any: [...] }`"},
	"method":    {kinds: []ir.WireOptValueKind{ir.WireOptString}, description: "a string literal such as \"GET\" or \"POST\""},
	"path":      {kinds: []ir.WireOptValueKind{ir.WireOptString}, description: "a string literal route such as \"/api/items/:id\""},
	"transport": {kinds: []ir.WireOptValueKind{ir.WireOptString}, description: "a string literal (\"http\", \"ws\", \"sse\" or \"raw\")"},
	"maxBody":   {kinds: []ir.WireOptValueKind{ir.WireOptInt}, description: "an int literal (bytes)"},
	"buffer":    {kinds: []ir.WireOptValueKind{ir.WireOptBool, ir.WireOptInt}, description: "a bool or int literal"},
}

type wireOptionValidator struct {
	pc       *PassContext
	reported map[diag.TextSpan]bool
}

func newWireOptionValidator(pc *PassContext) *wireOptionValidator {
	return &wireOptionValidator{pc: pc, reported: map[diag.TextSpan]bool{}}
}

func knownWireOptionNames() string {
	names := make([]string, 0, len(wireOptionRules))
	for name := range wireOptionRules {
		names = append(names, name)
	}

	sort.Strings(names)
	return strings.Join(names, ", ")
}

func (v *wireOptionValidator) validate(options map[string]ir.WireOptValue) {
	names := make([]string, 0, len(options))
	for name := range options {
		names = append(names, name)
	}

	sort.Strings(names)
	for _, name := range names {
		value := options[name]
		rule, known := wireOptionRules[name]
		if !known {
			v.report(value.NameSpan, diag.ErrWireUnknownOption, name, knownWireOptionNames())
			continue
		}

		if !wireOptionKindAllowed(rule, value.Kind) {
			v.report(value.Span, diag.ErrWireOptionInvalidValue, name, rule.description)
		}
	}
}

func (v *wireOptionValidator) report(span diag.TextSpan, code diag.DiagnosticCode, args ...any) {
	if v.reported[span] {
		return
	}

	v.reported[span] = true
	v.pc.Diag.Report(code, span, args...)
}

func wireOptionKindAllowed(rule wireOptionRule, kind ir.WireOptValueKind) bool {
	for _, k := range rule.kinds {
		if k == kind {
			return true
		}
	}

	return false
}
