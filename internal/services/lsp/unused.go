package lsp

import (
	"fmt"
	"regexp"
	"strings"

	"go.lsp.dev/protocol"

	"sova/internal/diag"
	"sova/internal/ir"
	"sova/internal/services/compiler"
)

const (
	codeUnusedVariable = "unused-variable"
	codeUnusedImport   = "unused-import"
)

type unusedFinding struct {
	code      string
	message   string
	name      diag.TextSpan
	stmt      diag.TextSpan
	removable bool
}

func unusedFindings(c *compiler.CompilerContext, file *ir.File, filename string) []unusedFinding {
	if file == nil || !inWorkspace(filename) {
		return nil
	}

	idx := xrefsOf(c)
	var out []unusedFinding
	out = append(out, unusedImports(c, idx, file, filename)...)

	topLevel := map[ir.Stmt]bool{}
	for _, st := range file.Statements {
		topLevel[st] = true
	}

	ir.WalkStmts(file.Statements, func(n ir.Node) ir.WalkAction {
		decl, ok := n.(*ir.VarDeclStmt)
		if !ok || topLevel[decl] || len(decl.Annotations) > 0 {
			return ir.WalkContinue
		}

		for _, tgt := range decl.Targets {
			if tgt.Name == nil || tgt.Name.Sym == 0 || strings.HasPrefix(tgt.Name.Name, "_") {
				continue
			}

			occurrences := idx.occurrences(tgt.Name.Sym)
			if len(occurrences) != 1 || !occurrences[0].isDecl {
				continue
			}

			out = append(out, unusedFinding{
				code:      codeUnusedVariable,
				message:   fmt.Sprintf("%s is declared but never used", tgt.Name.Name),
				name:      tgt.Name.Span,
				stmt:      decl.Span(),
				removable: len(decl.Targets) == 1 && sideEffectFree(decl.Init),
			})
		}

		return ir.WalkContinue
	})

	return out
}

func unusedImports(c *compiler.CompilerContext, idx *xrefIndex, file *ir.File, filename string) []unusedFinding {
	var src string
	if m := mappersOf(c).forFile(filename); m != nil {
		src = m.content
	}

	var out []unusedFinding
	for _, st := range file.Statements {
		imp, ok := st.(*ir.ImportStmt)
		if !ok || imp.Span().StartLn == 0 || imp.UsingAll || len(imp.UsingList) > 0 {
			continue
		}

		alias := imp.Alias
		if alias == "" {
			parts := strings.Split(imp.Path.String(), "/")
			alias = parts[len(parts)-1]
		}

		if importUsed(idx, alias, filename) || qualifiedUse(src, alias, imp.Span().StartLn) {
			continue
		}

		out = append(out, unusedFinding{
			code:      codeUnusedImport,
			message:   fmt.Sprintf("import %q is not used", imp.Path.String()),
			name:      imp.Span(),
			stmt:      imp.Span(),
			removable: true,
		})
	}

	return out
}

func importUsed(idx *xrefIndex, alias, filename string) bool {
	for id, sym := range idx.symbols {
		if sym.Kind != ir.SK_Package || sym.Name != alias {
			continue
		}

		for _, occ := range idx.refs[id] {
			if occ.span.File == filename {
				return true
			}
		}
	}

	return false
}

func qualifiedUse(src, alias string, importLine int) bool {
	if src == "" {
		return true
	}

	re := regexp.MustCompile(`\b` + regexp.QuoteMeta(alias) + `\s*\.`)
	for i, line := range strings.Split(src, "\n") {
		if i+1 != importLine && re.MatchString(line) {
			return true
		}
	}

	return false
}

func sideEffectFree(e ir.Expr) bool {
	if e == nil {
		return true
	}

	pure := true
	ir.Walk(e, func(n ir.Node) ir.WalkAction {
		switch n.(type) {
		case *ir.FuncCallExpr, *ir.ComposableCallExpr, *ir.NewExpr, *ir.AssignmentExpr,
			*ir.PrefixUnaryExpr, *ir.PostfixUnaryExpr, *ir.IndexExpr, *ir.SliceRangeExpr,
			*ir.OptionUnwrapExpr, *ir.AsExpr, *ir.ChanInitExpr, *ir.SessionExpr:
			pure = false
			return ir.WalkStop
		}

		return ir.WalkContinue
	})

	return pure
}

func unusedDiagnostics(c *compiler.CompilerContext, file *ir.File, filename string) []protocol.Diagnostic {
	var out []protocol.Diagnostic
	for _, f := range unusedFindings(c, file, filename) {
		out = append(out, protocol.Diagnostic{
			Range:    rangeOf(c, f.name),
			Severity: protocol.DiagnosticSeverityHint,
			Code:     f.code,
			Source:   "sova",
			Message:  f.message,
			Tags:     []protocol.DiagnosticTag{protocol.DiagnosticTagUnnecessary},
		})
	}

	return out
}
