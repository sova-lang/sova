package lsp

import (
	"fmt"
	"strings"

	"go.lsp.dev/protocol"

	"sova/internal/ir"
	"sova/internal/services/compiler"
)

const (
	tierLocal = iota
	tierPackage
	tierModule
	tierBuiltin
	tierKeyword
)

type completionData struct {
	Typ  ir.TypID `json:"typ,omitempty"`
	Tier int      `json:"tier"`
}

func itemData(item *protocol.CompletionItem) *completionData {
	if data, ok := item.Data.(*completionData); ok {
		return data
	}

	data := &completionData{Tier: -1}
	item.Data = data
	return data
}

func setItemType(item *protocol.CompletionItem, typ ir.TypID) {
	itemData(item).Typ = typ
}

func setItemTier(item *protocol.CompletionItem, tier int) {
	itemData(item).Tier = tier
}

func symbolType(c *compiler.CompilerContext, id ir.SymID) ir.TypID {
	if id == 0 {
		return 0
	}

	if sym, _ := lookupSymbol(c, id); sym != nil {
		return sym.Typ
	}

	return 0
}

type completionContext struct {
	c        *compiler.CompilerContext
	file     *ir.File
	src      string
	pos      protocol.Position
	expected ir.TypID
	snippets bool
	nextChar byte
}

func newCompletionContext(c *compiler.CompilerContext, file *ir.File, src string, pos protocol.Position, snippets bool) *completionContext {
	cc := &completionContext{c: c, file: file, src: src, pos: pos, snippets: snippets}
	offset := positionToOffset(src, pos)
	for offset < len(src) && isIdentChar(src[offset]) {
		offset++
	}

	if offset < len(src) {
		cc.nextChar = src[offset]
	}

	cc.expected = cc.expectedType()
	return cc
}

func (cc *completionContext) expectedType() ir.TypID {
	if sym, active := activeCallAt(cc.c, cc.file, cc.src, cc.pos); sym != nil {
		if fnTy, ok := cc.c.TypeUniverse.GetByID(sym.Typ); ok && fnTy.Kind == ir.TK_Function && len(fnTy.Func.Params) > 0 {
			idx := int(active)
			if idx >= len(fnTy.Func.Params) {
				last := fnTy.Func.Params[len(fnTy.Func.Params)-1]
				if !last.IsVariadic {
					return 0
				}

				idx = len(fnTy.Func.Params) - 1
			}

			if param := fnTy.Func.Params[idx]; param != nil && param.Type != nil {
				return param.Type.Typ
			}
		}
	}

	if strings.HasPrefix(strings.TrimSpace(cc.linePrefix()), "return ") {
		cursor := position{line: int(cc.pos.Line) + 1, col: runeColumn(cc.c, cc.file, cc.pos) + 1}
		if enc := findEnclosingFunc(cc.file, cursor); enc != nil && enc.Return != nil {
			return enc.Return.Typ
		}
	}

	return 0
}

func (cc *completionContext) linePrefix() string {
	offset := positionToOffset(cc.src, cc.pos)
	start := offset
	for start > 0 && cc.src[start-1] != '\n' {
		start--
	}

	return cc.src[start:offset]
}

func (cc *completionContext) atStatementStart() bool {
	prefix := cc.linePrefix()
	trimmed := strings.TrimLeft(prefix, " \t")
	for i := 0; i < len(trimmed); i++ {
		if !isIdentChar(trimmed[i]) {
			return false
		}
	}

	return true
}

func (cc *completionContext) matchesExpected(typ ir.TypID) bool {
	if cc.expected == 0 || typ == 0 {
		return false
	}

	if typ == cc.expected {
		return true
	}

	tt := cc.c.TypeUniverse
	if ty, ok := tt.GetByID(typ); ok && ty.Kind == ir.TK_Function && ty.Func.ReturnType == cc.expected {
		return true
	}

	if exp, ok := tt.GetByID(cc.expected); ok && exp.Kind == ir.TK_Option && exp.ElemType == typ {
		return true
	}

	return false
}

func (cc *completionContext) finalize(items []protocol.CompletionItem) []protocol.CompletionItem {
	for i := range items {
		item := &items[i]
		data := itemData(item)
		tier := data.Tier
		if tier < 0 {
			tier = defaultTier(item)
		}

		boost := 1
		if cc.matchesExpected(data.Typ) {
			boost = 0
			item.Preselect = cc.expected != 0 && data.Typ == cc.expected
		}

		if item.SortText == "" {
			item.SortText = fmt.Sprintf("%d%d_%s", boost, tier, strings.ToLower(item.Label))
		}
		if cc.snippets && item.InsertText == "" {
			cc.applyCallSnippet(item, data.Typ)
		}

		item.Data = nil
	}

	return items
}

func defaultTier(item *protocol.CompletionItem) int {
	switch {
	case strings.HasPrefix(item.Detail, "local ") || strings.HasPrefix(item.Detail, "param "):
		return tierLocal
	case item.Kind == protocol.CompletionItemKindModule:
		return tierModule
	case item.Kind == protocol.CompletionItemKindKeyword:
		return tierKeyword
	}

	return tierPackage
}

func (cc *completionContext) applyCallSnippet(item *protocol.CompletionItem, typ ir.TypID) {
	if item.Kind != protocol.CompletionItemKindFunction && item.Kind != protocol.CompletionItemKindMethod {
		return
	}

	if cc.nextChar == '(' {
		return
	}

	if exp, ok := cc.c.TypeUniverse.GetByID(cc.expected); ok && exp.Kind == ir.TK_Function {
		return
	}

	fnTy, ok := cc.c.TypeUniverse.GetByID(typ)
	if !ok || fnTy.Kind != ir.TK_Function {
		return
	}

	var params []string
	for i, p := range fnTy.Func.Params {
		if p == nil || p.Default != nil || p.IsVariadic {
			continue
		}

		name := p.Name.Name
		if name == "" {
			name = fmt.Sprintf("arg%d", i+1)
		}

		params = append(params, fmt.Sprintf("${%d:%s}", len(params)+1, name))
	}

	item.InsertText = item.Label + "(" + strings.Join(params, ", ") + ")"
	if len(params) == 0 {
		item.InsertText += "$0"
	}

	item.InsertTextFormat = protocol.InsertTextFormatSnippet
}

var statementSnippets = []struct {
	keyword string
	snippet string
}{
	{"if", "if ${1:condition} {\n\t$0\n}"},
	{"for", "for ${1:item} in ${2:items} {\n\t$0\n}"},
	{"while", "while ${1:condition} {\n\t$0\n}"},
	{"switch", "switch ${1:value} {\ncase ${2:match}:\n\t$0\n}"},
	{"let", "let ${1:name} = $0"},
	{"const", "const ${1:name} = $0"},
	{"return", "return $0"},
	{"guard", "guard ${1:condition} return $0"},
	{"func", "func ${1:name}($2) {\n\t$0\n}"},
	{"defer", "defer $0"},
	{"go", "go $0"},
	{"break", "break"},
	{"continue", "continue"},
}

func (cc *completionContext) keywordCompletions() []protocol.CompletionItem {
	if !cc.atStatementStart() {
		return nil
	}

	var out []protocol.CompletionItem
	for _, s := range statementSnippets {
		item := protocol.CompletionItem{Label: s.keyword, Kind: protocol.CompletionItemKindKeyword}
		if cc.snippets && strings.Contains(s.snippet, "$") {
			item.InsertText = s.snippet
			item.InsertTextFormat = protocol.InsertTextFormatSnippet
			item.Kind = protocol.CompletionItemKindSnippet
			item.Detail = strings.SplitN(s.snippet, "\n", 2)[0]
		}

		setItemTier(&item, tierKeyword)
		out = append(out, item)
	}

	return out
}

func (cc *completionContext) stdImportCompletions() []protocol.CompletionItem {
	taken := map[string]bool{}
	for _, st := range cc.file.Statements {
		if imp, ok := st.(*ir.ImportStmt); ok {
			taken[imp.Path.String()] = true
			if imp.Alias != "" {
				taken[imp.Alias] = true
			}
		}
	}

	m := NewMapper(cc.src)
	var out []protocol.CompletionItem
	for _, name := range compiler.StdPackages() {
		path := "std/" + name
		if taken[path] || taken[name] {
			continue
		}

		item := protocol.CompletionItem{
			Label:               name,
			Kind:                protocol.CompletionItemKindModule,
			Detail:              fmt.Sprintf("import %q", path),
			AdditionalTextEdits: []protocol.TextEdit{importInsertion(m, cc.file, path)},
		}

		setItemTier(&item, tierModule)
		out = append(out, item)
	}

	return out
}
