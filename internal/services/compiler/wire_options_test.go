package compiler

import (
	"strings"
	"testing"

	"sova/internal/diag"
)

func TestWireOptionDiagnostics(t *testing.T) {
	errs := checkWireSources(t, map[string]string{"app.sova": `package app on backend

const limit: int = 10

wire ruleset typo(authN: false)

wire(authN: false) func a(): int { return 1 }
wire(authn: "no") func b(): int { return 1 }
wire(maxBody: limit) func c(): int { return 1 }
wire(authz: ["a", 1]) func d(): int { return 1 }
wire(maxBody: -1, authz: { any: ["x"] }) func e(): int { return 1 }

wire(methd: "GET") {
    func f(): int { return 1 }
    func g(): int { return 1 }
}
`})

	unknown := 0
	invalid := 0
	for _, d := range errs {
		switch d.DiagnosticCode {
		case diag.ErrWireUnknownOption:
			unknown++
		case diag.ErrWireOptionInvalidValue:
			invalid++
		default:
			t.Fatalf("unexpected diagnostic: %s", d.Msg)
		}
	}

	if unknown != 3 || invalid != 3 {
		t.Fatalf("want 3 unknown-option and 3 invalid-value errors, got %d and %d", unknown, invalid)
	}
}

func TestWireAuthzSemantics(t *testing.T) {
	out := compileWireSources(t, map[string]string{"app.sova": `package app on backend

wire(authz: ["admin", "moderator"]) func anyOf(): int { return 1 }
wire(authz: { all: ["billing", "admin"] }) func allOf(): int { return 2 }
wire(authz: { any: ["editor", "admin"] }) func anyMap(): int { return 3 }

func main() {
}
`})

	requireContains(t, out.goSource, "output.go",
		`!__session.hasRole("admin") && !__session.hasRole("moderator")`,
		`!__session.hasRole("billing") || !__session.hasRole("admin")`,
		`!__session.hasRole("editor") && !__session.hasRole("admin")`,
	)
}

func TestWireRulesetOnGroupAppliesToMembers(t *testing.T) {
	out := compileWireSources(t, map[string]string{"app.sova": `package app on backend

wire ruleset staff(authz: ["staff"], method: "GET")

wire:staff(authn: false) {
    func reports(): int { return 1 }
    wire(authz: ["auditor"]) func audit(): int { return 2 }
}

func main() {
}
`})

	requireContains(t, out.goSource, "output.go", `"GET /api/app/reports"`, `"GET /api/app/audit"`, `__session.hasRole("staff")`, `__session.hasRole("auditor")`)
	if strings.Count(out.goSource, `__session.Auth &&`) != 0 {
		t.Fatalf("group option authn: false must override the default\n%s", out.goSource)
	}
}

func TestWireStateResolvesUnqualified(t *testing.T) {
	out := compileWireSources(t, map[string]string{
		"backend.sova": `package app/backend on backend

wire(authn: false) func ping(n: int): int {
    return n + 1
}

func main() {
}
`,
		"frontend.sova": `package app/frontend on frontend

import "app/backend"

func main() {
    let v, st = backend.ping(1)
    if st == WireState.Ok && st != backend.WireState.Forbidden {
        println(v)
    }
}
`,
	})

	requireContains(t, out.jsSource, "output.js", "const WireState = Object.freeze(", "== WireState.Ok", "!= WireState.Forbidden")
}

func TestGetWireComplexParamsTravelAsJSON(t *testing.T) {
	out := compileWireSources(t, map[string]string{
		"backend.sova": `package app/backend on backend

type Filter {
    shared name: string = ""
}

wire(authn: false) func findItems(f: Filter, @header("X-Ids") ids: []int, limit: int): int {
    return len(ids) + limit
}

func main() {
}
`,
		"frontend.sova": `package app/frontend on frontend

import "app/backend"

func main() {
    let n, _ = backend.findItems(new backend.Filter(name: "x"), [1, 2], 3)
    println(n)
}
`,
	})

	requireContains(t, out.goSource, "output.go", "json.Unmarshal([]byte(raw)")
	requireContains(t, out.jsSource, "output.js", `__qs.set("f", JSON.stringify(`, `__headers["X-Ids"] = JSON.stringify(`, `__qs.set("limit", String(`)
}

func TestWireParamBindingNamesAreFolded(t *testing.T) {
	out := compileWireSources(t, map[string]string{"app.sova": `package app on backend

const tokenHeader: string = "X-" + "Token"

wire(authn: false, method: "GET", path: "/search/:uid")
func search(@query("term") q: string, @header(tokenHeader) token: string, @cookie("sid") sid: string, @path("uid") user: string): string {
    return q + token + sid + user
}

wire(authn: false, method: "POST")
func save(@body("payload") data: string): string {
    return data
}

func main() {
}
`})

	requireContains(t, out.goSource, "output.go", `Query().Get("term")`, `Header.Get("X-Token")`, `Cookie("sid")`, `PathValue("uid")`, `__body["payload"]`)
}

func TestWiredVarsReadAsValues(t *testing.T) {
	out := compileWireSources(t, map[string]string{
		"backend.sova": `package app/backend on backend

wire(authn: false) const version: string = "1.0"
wire(authn: false) let counter: int = 0
@reactive wire(authn: false) let ticks: int = 0

wire(authn: false) func bump(): int {
    counter = counter + 1
    return counter
}

func main() {
    let v = version
    println(v)
}
`,
		"frontend.sova": `package app/frontend on frontend

import "app/backend"
import "app/backend" using { ticks }

func show(): string {
    return backend.version + (backend.counter as string) + (backend.ticks as string) + (ticks as string)
}

func main() {
    println(show())
}
`,
	})

	requireContains(t, out.goSource, "output.go", `string = "1.0"`)
	requireContains(t, out.jsSource, "output.js", "__cache !== null", "(await ", ".value)")
	requireNotContains(t, out.jsSource, "output.js", "return [__sovaReify(null, {kind:\"primitive\",prim:\"string\"})")
}
