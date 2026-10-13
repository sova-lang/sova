package lsp

import (
	"context"
	"sort"

	"go.lsp.dev/protocol"

	"sova/internal/ir"
	"sova/internal/services/compiler"
)

func (s *Server) PrepareTypeHierarchy(ctx context.Context, params *protocol.TextDocumentPositionParams) ([]typeHierarchyItem, error) {
	return withSnapshot(s, func(snap *Snapshot, c *compiler.CompilerContext) ([]typeHierarchyItem, error) {
		sym, _ := symbolAtCursor(c, params.TextDocument.URI, params.Position)
		idx := xrefsOf(c)
		symbol, ok := idx.symbols[sym]
		if !ok || symbol.Typ == 0 || idx.typeSym[symbol.Typ] != sym {
			return nil, nil
		}

		if item, ok := typeItem(c, snap, symbol.Typ); ok {
			return []typeHierarchyItem{item}, nil
		}

		return nil, nil
	})
}

func (s *Server) Supertypes(ctx context.Context, params *typeHierarchyParams) ([]typeHierarchyItem, error) {
	return withSnapshot(s, func(snap *Snapshot, c *compiler.CompilerContext) ([]typeHierarchyItem, error) {
		ty, ok := hierarchyType(c, params.Item)
		if !ok || ty.Kind != ir.TK_Struct {
			return []typeHierarchyItem{}, nil
		}

		return typeItems(c, snap, ty.Struct.Implements), nil
	})
}

func (s *Server) Subtypes(ctx context.Context, params *typeHierarchyParams) ([]typeHierarchyItem, error) {
	return withSnapshot(s, func(snap *Snapshot, c *compiler.CompilerContext) ([]typeHierarchyItem, error) {
		ty, ok := hierarchyType(c, params.Item)
		if !ok || ty.Kind != ir.TK_Interface {
			return []typeHierarchyItem{}, nil
		}

		var implementers []ir.TypID
		for _, candidate := range c.TypeUniverse.All() {
			if candidate.Kind != ir.TK_Struct {
				continue
			}

			for _, iface := range candidate.Struct.Implements {
				if iface == ty.ID {
					implementers = append(implementers, candidate.ID)
					break
				}
			}
		}

		return typeItems(c, snap, implementers), nil
	})
}

func hierarchyType(c *compiler.CompilerContext, item typeHierarchyItem) (*ir.Type, bool) {
	if item.Data == nil {
		return nil, false
	}

	return c.TypeUniverse.GetByID(ir.TypID(item.Data.Typ))
}

func typeItems(c *compiler.CompilerContext, snap *Snapshot, types []ir.TypID) []typeHierarchyItem {
	out := []typeHierarchyItem{}
	for _, typ := range types {
		if item, ok := typeItem(c, snap, typ); ok {
			out = append(out, item)
		}
	}

	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func typeItem(c *compiler.CompilerContext, snap *Snapshot, typ ir.TypID) (typeHierarchyItem, bool) {
	idx := xrefsOf(c)
	sym, ok := idx.typeSym[typ]
	if !ok {
		return typeHierarchyItem{}, false
	}

	ty, ok := c.TypeUniverse.GetByID(typ)
	if !ok {
		return typeHierarchyItem{}, false
	}

	for _, occ := range idx.refs[sym] {
		if !occ.isDecl {
			continue
		}

		kind := protocol.SymbolKindClass
		switch ty.Kind {
		case ir.TK_Interface:
			kind = protocol.SymbolKindInterface
		case ir.TK_Enum:
			kind = protocol.SymbolKindEnum
		}

		rng := rangeOf(c, occ.span)
		return typeHierarchyItem{
			Name:           idx.symbols[sym].Name,
			Kind:           kind,
			Detail:         idx.symbols[sym].PackagePath,
			URI:            uriForSpan(c, snap, occ.span),
			Range:          rng,
			SelectionRange: rng,
			Data:           &typeHierarchyData{Typ: uint64(typ)},
		}, true
	}

	return typeHierarchyItem{}, false
}
