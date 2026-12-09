package lsp

import (
	"fmt"
	"strings"

	"sova/internal/ir"
)

func sideName(side ir.SideKind) string {
	switch side {
	case ir.SideFrontend:
		return "frontend"
	case ir.SideBackend:
		return "backend"
	case ir.SideTest:
		return "test"
	}

	return "shared"
}

func wireEndpoint(spec *ir.WireSpec) string {
	endpoint := strings.TrimSpace(spec.Method + " " + spec.Path)
	if spec.Transport != "" && spec.Transport != "http" {
		endpoint += " (" + spec.Transport + ")"
	}

	return endpoint
}

func wireAccess(spec *ir.WireSpec) string {
	var parts []string
	if spec.RequireAuthN {
		parts = append(parts, "authenticated")
	}

	if len(spec.RequiredRoles) > 0 {
		if spec.RequireAllOf {
			parts = append(parts, "roles (all of): "+strings.Join(spec.RequiredRoles, ", "))
		} else {
			parts = append(parts, "roles (any of): "+strings.Join(spec.RequiredRoles, ", "))
		}
	}

	if spec.Ruleset != "" {
		parts = append(parts, "ruleset: "+spec.Ruleset)
	}

	if spec.UsesSession {
		parts = append(parts, "uses session")
	}

	return strings.Join(parts, ", ")
}

func wireHover(decl wiredDecl) string {
	spec := decl.fn.Wire
	text := fmt.Sprintf("**wire** on %s: `%s`", sideName(decl.side), wireEndpoint(spec))
	if access := wireAccess(spec); access != "" {
		text += " - " + access
	}

	return text
}

func (x *xrefIndex) crossSideCallers(sym ir.SymID) int {
	decl, ok := x.wired[sym]
	if !ok {
		return 0
	}

	count := 0
	for _, occ := range x.refs[sym] {
		if occ.isDecl {
			continue
		}

		if side := x.sides[occ.span.File]; side != decl.side && side != ir.SideShared {
			count++
		}
	}

	return count
}
