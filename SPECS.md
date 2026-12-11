# Sova Language Specification (SPECS.md)

Machine-readable specification of the Sova language, its standard library and its toolchain. It is written for AI agents and tools that need to read, write or review Sova code without prior knowledge.

## How to read this document

- **Source of truth.** This spec was checked against the compiler in this repository (`Sova.g4`, `internal/ir`, `internal/passes`, `internal/codegen`, `internal/cli`, `std/`) and against `sova` v0.2.0. Probe programs were compiled with `sova check`, `sova compile`, `go build` and `node --check`. Where the docs site (`docs/docs`) or the design notes disagree with the compiler, the compiler wins.
- **Markers.**
  - `RULE:` normative behavior. Code that breaks it does not compile or does not behave.
  - `NOTE:` a discrepancy between the docs and the compiler, or a non-obvious detail.
  - `BUG:` code that passes the checker but miscompiles or misbehaves on one backend. Avoid these patterns.
  - `STATUS: planned` the feature is documented or parsed but not implemented.
- **Syntax blocks** use EBNF. Lowercase rules are parser rules, uppercase rules are tokens.
- **Diagnostic codes** have the form `<LEVEL>.<CAT>.<NNNN>`, for example `ERR.SEM.0074`. The numbers depend on the compiler version (see [Diagnostics](#diagnostics)).

## Contents

1. [Agent cheat sheet](#agent-cheat-sheet)
2. [Core Language](#core-language)
3. [Sides and Wiring](#sides-and-wiring), [Sessions](#sessions), [Concurrency](#concurrency), [Deployment and Runtime](#deployment-and-runtime)
4. [Annotations](#annotations), [Synth (Custom Annotations)](#synth-custom-annotations), [Embed](#embed), [Frontend and Composables](#frontend-and-composables), [Strix](#strix)
5. [Interop (extern)](#interop-extern), [npm and Bundling](#npm-and-bundling), [Standard Library](#standard-library), [Libraries](#libraries)
6. [Projects and sova.toml](#projects-and-sovatoml), [CLI](#cli), [Testing](#testing), [Debugging and LSP](#debugging-and-lsp), [Compiler Pipeline](#compiler-pipeline), [Diagnostics](#diagnostics)

## Agent cheat sheet

### Mental model

- Sova is one language compiled to two targets. Backend code becomes a single Go file and binary. Frontend code becomes a single JS bundle. `shared` code is emitted to both.
- Every file has exactly one side in its header: `package app/x on backend|frontend|shared|test|synth`. Without `on`, the side is `shared`.
- The only way to cross from one side to the other is `wire`. A `wire func` in a backend file becomes an HTTP (or WS) endpoint plus a typed async client stub on the frontend. A `wire func` in a frontend file becomes a server-to-client push, called through a session handle (`@.f()`).
- There are no `async`/`await` keywords. Asynchrony propagates automatically from wire calls, channel operations and `async` externs.
- There are no exceptions in user code. Errors are values (`error("msg")`, `option<error>`), and wire calls return `(value, WireState)`.

### Minimal wired app

```sova
package app/backend on backend

wire(authn: false) func getGreeting(name: string): string {
    return "Hello, " + name
}

func main() {
}
```

```sova
package app/frontend on frontend

import "app/backend"

func main() {
    let text, state = backend.getGreeting("Sova")
    if state == backend.WireState.Ok {
        println(text)
    }
}
```

### Rules that prevent most mistakes

1. Destructure every backend wire call: `let v, st = pkg.f(x)`. Compare the state with `WireState.Ok` (the bare name resolves everywhere; `pkg.WireState.Ok` also works).
2. Call wires from functions (`main()` or below), never from top-level initializers (`ERR.SEM.0012`).
3. Backend code may call a backend wired func directly (`let v, st = login(x)`): it runs the implementation with the current session, skips authn/authz and returns `(value, WireState.Ok)`. `@` outside a wired function body (helpers, methods, `main`) is the current session, like `sessions.current()`, and turns on the session manager.
4. A plain `wire let` / `wire const` reads as a plain value: on the backend it is an ordinary variable, on the frontend every read is an async fetch (consts are cached after the first successful fetch). Use `@reactive wire let` for pushed, reactive values.
5. The `sova_session` cookie is always HMAC-signed. Set `WIRE_SESSION_SECRET` (or `[wire] session_secret`) in production.
6. `authz: ["a", "b"]` requires ANY of the listed roles. Use `authz: { all: [...] }` to require all of them (`{ any: [...] }` is the explicit any-of form). Option values must be literals of the right kind, and unknown option names are errors (ERR.SEM.0075 / ERR.SEM.0076).
7. HTTP routes are REST-shaped and derived from the function name: `getTodo(id)` becomes `GET /api/<pkg>/todo/:id`. Parameters named `id`, `key`, `slug` or `name` become path segments. Struct, slice, array, map, option, tuple and enum parameters that land in the query string, a header or a path segment travel as JSON strings.
8. Convert to string with `x as string`. `string(x)` is a syntax error.
9. Lambdas are `func(x: int): int { return x }`. There is no arrow syntax.
10. `when` needs a final `_ => expr` arm and has no patterns.
11. Mind the precedence traps: `??` binds looser than `==` (write `(x ?? 0) == 1`), and the ternary is left-associative (parenthesize nested ternaries).
12. Strix calls `view()` once. Only function children (`P { func(): any { return ... } }`), function-valued attributes, `Show`, `For`, `TrailView`, `bind` and `effect` are reactive.
13. A composable body is only valid after a call (`Div() { ... }`) or as a bare child inside another composable body (`H1 { "x" }`). Composables work unqualified (`import "strix/dom" using *`) and package-qualified (`dom.Div() { ... }`).
14. Inside `if`/`for`/`while`/`switch` children of a composable body, every expression statement (call, composable call, bare child, literal) becomes a child. Children keep their source order.
15. Synths (custom annotations) only register in `on synth` files (elsewhere `ERR.SEM.0079`). At the use site, only trailing params that have defaults may be omitted.
16. Test files are files whose header is `on test`. Put `setup`/`teardown` at file or group level, never inside a `test` body.
17. There are no open `BUG:` entries. Gaps between docs and compiler and small backend differences are marked `NOTE:` in each section.

### Where to look

| Task | Section |
|---|---|
| Write ordinary code (types, control flow, generics, enums) | [Core Language](#core-language) |
| Expose backend logic to the frontend, auth, routes | [Sides and Wiring](#sides-and-wiring), [Sessions](#sessions) |
| Build UI | [Frontend and Composables](#frontend-and-composables), [Strix](#strix) |
| Call Go or JS libraries, npm | [Interop (extern)](#interop-extern), [npm and Bundling](#npm-and-bundling) |
| Find a std function | [Standard Library](#standard-library) |
| Configure a project, run, build, test | [Projects and sova.toml](#projects-and-sovatoml), [CLI](#cli), [Testing](#testing) |
| Understand a compiler error | [Diagnostics](#diagnostics) |
| Change the compiler | [Compiler Pipeline](#compiler-pipeline), [CLAUDE.md](CLAUDE.md) |

## Core Language

Verified against compiler sources (`Sova.g4`, `internal/ir/visitor.go`, `internal/passes/pass_infer_types.go`) and by compiling probes with `sova check` / `sova compile` and running the Go and JS output. Where docs and compiler disagree, the compiler wins and the gap is marked `NOTE:`. `BUG:` marks behavior that type-checks but miscompiles on one backend; avoid those patterns.

### Lexical Structure

```ebnf
WS          = [ \t\r\n]+                       (* skipped; newlines are NOT significant *)
SEMI        = ";"                              (* skipped everywhere; optional statement separator *)
COMMENT     = "//" ~[\r\n]*                    (* skipped *)
MULTI       = "/*" .*? "*/"                    (* skipped, non-nesting *)
DOC_LINE    = "///" ~[\r\n]*                   (* hidden channel; attached as doc *)
DOC_BLOCK   = "/**" .*? "*/"                   (* hidden channel; attached as doc *)
ID          = [a-zA-Z_][a-zA-Z0-9_]*           (* ASCII only *)
INT_LIT     = [0-9]+ | "0x" [0-9a-fA-F]+ | "0b" [01]+
FLOAT_LIT   = [0-9]+ "." [0-9]+                (* no exponent, no leading/trailing dot *)
STRING_LIT  = '"' ( ~["\\] | "\\" . )* '"'     (* may span lines *)
TEMPLATE    = "`" ( ~[`\\] | "\\" . )* "`"     (* may span lines; ${expr} interpolation *)
CHAR_LIT    = "'" . "'"                        (* exactly ONE character, no escapes *)
```

- RULE: Statements are separated by whitespace; `;` is lexically skipped (`let x = 1; println(x)` is legal). Because `;` is discarded it can never be a grammar separator (e.g. the C-style `for` uses `,`).
- RULE: Doc comments (`///` lines or `/** */`) attach to the immediately following declaration (func, type, enum, interface, mixin, alias, field, method). Consecutive doc lines merge; a gap of more than one line breaks the chain. Leading `* ` in blocks is stripped.
- RULE: String escapes (`"..."`): `\"` `\\` `\n` `\t` `\r`. Any other `\x` is kept verbatim as backslash + char (no `\u`, no `\0`).
- RULE: Template escapes: `` \` `` `\$` `\\` `\n` `\t` `\r`. `${expr}` takes any full expression (sub-parsed with the expression grammar, braces may nest). Result type is always `string`. Non-string parts are stringified by the host.
- RULE: Char literals hold exactly one code point: `'A'`. `'\n'` is a lexer error. Use `10 as char` for control chars.
- RULE: Int literals are `int` (64-bit). Hex/binary are parsed as uint64 then reinterpreted as int64. No `_` digit separators, no octal, no suffixes.
- RULE: Float literals require digits on both sides of `.`: `1.0`, not `1.` or `.5`. No exponent form (`1e3` is invalid).

Keywords (hard, cannot be identifiers):

```
any as assert asSession async backend bool break byte case cast chan char const continue
default defer else emit enum extern false float for frontend func go group guard if
implements import in instanceof int interface let mixin new none on op option package
parallel private return ruleset select setup setupAll shared string switch synth
teardown teardownAll test true type using when while wire with _
```

- Soft keywords `where`, `to`, `append`, `tag` are usable as identifiers (function, field, method, variable, param names).
- `frontend`, `backend`, `shared`, `synth` are also accepted as package path segments and as bare identifier expressions (e.g. a package named `backend`).
- Not keywords: `this`, `some`, `null`, `self`, `void`, `class`. `null` does not exist; `some(...)` does not exist.
- Multi-char tokens with lexing consequences: `map<` is ONE token (write `map<K, V>`, never `map <K, V>`); `else if` is ONE token with exactly one space; `>>` is a shift token (see Types).

### File Header

```ebnf
file       = header? stmt* EOF ;
header     = packageDecl? sideDecl | sideDecl? packageDecl ;   (* either order *)
packageDecl= "package" pkgIdent ("/" pkgIdent)* ;
sideDecl   = "on" ( "frontend" | "shared" | "backend" ("(" ID ")")? | "test" | "synth" ) ;
```

```sova
package myapp/users on backend
```

- RULE: Header is optional. Missing package => package `main`; missing side => `shared`.
- RULE: Canonical form is `package a/b on <side>` as the first line.
- Sides: `backend` (Go only), `frontend` (JS only), `shared` (both), `test` (test files, `*.test.sova`), `synth` (custom-annotation packages). Side semantics are specified in the Sides section.
- `on backend(name)` parses and is preserved by the formatter, but the compiler currently ignores the target. STATUS: planned.
- A `func` may carry its own side after the return type: `func f(): int on backend { ... }`.

### Packages and Imports

```ebnf
importStmt = "import" STRING_LIT ( "using" ( "*" | "{" ID ("," ID)* "}" ) )? ;
```

```sova
import "std/strings"                      // qualified: strings.toUpper(...)
import "proj/util" using *                // all public names unqualified (qualified still works)
import "proj/other" using { triple, Thing }
```

- RULE: A package is the set of all files declaring the same `package` path. Files of one package see each other's top-level names without import.
- RULE: The qualifier for an imported package is the LAST path segment (`import "proj/util"` -> `util.double(2)`, `new util.Point(x: 1)`, type `util.Point`).
- RULE: Import resolution order: (1) `std/...` -> bundled stdlib (`$SOVA_HOME/std`, `<binary dir>/std`, `<binary dir>/../std`, `./std`); (2) a `[dependencies]` entry in `sova.toml` whose name prefixes the path; (3) directory `<project root>/<path>`; (4) any `.sova` file under the project declaring `package <path>`. Unresolved -> `cannot resolve import`.
- RULE: Directory layout is convention only; the `package` line is authoritative. Convention: `src/util/*.sova` declares `package <app>/util`.
- RULE: Qualified access is at most one level: `pkg.Name` (types: `pkg.Type`, `new pkg.Type(...)`, `implements pkg.Iface`).
- RULE: `using *` and `using { ... }` bring values, functions and types into scope. A type name imported this way works in every type annotation, alone or nested (`Point`, `[]Point`, `option<Point>`, `map<string, Point>`), as a parameter, return, field or `let` type. A type of the current package with the same name wins; among several `using` imports the first one in the file that declares the name wins.
- RULE: Visibility is name-based. Top-level names starting with exactly one `_` are package-private (`ERR.SEM.0039` on cross-package use). Names starting with `__` are exempt (framework-internal convention). There is no `pub`/`export`.
- RULE: Side import matrix: `shared` files import only `shared` packages; `backend` imports `shared|backend`; `frontend` imports `shared|frontend`. A package whose files mix sides, or that contains a `wire` declaration, counts as `shared`.
- `using X = T` (type alias) is a different statement; see Types.

### Types

```ebnf
typeAnnot = ":"? type ;                      (* colon optional: `x int` == `x: int` *)
type      = "int" | "float" | "string" | "char" | "bool" | "any" | "byte"
          | "option" "<" type ">"
          | ("[" "]")+ type                  (* slice, nestable: [][]int *)
          | "[" type INT_LIT "]"             (* fixed array: [int 3] *)
          | "map<" type "," type ">"
          | "(" tupleField ("," tupleField)* ")"   (* tupleField = (ID ":"?)? type *)
          | "func" "(" (ID ":")? type, ... ")" typeAnnot?
          | "chan" "<" type ">"
          | "?" (":" ref ("+" ref)*)? ("with" ref ("+" ref)*)?
          | pkgIdent ("." ID)? ("<" type ("," type)* ">")? ;
```

| Sova | Go | JS | Notes |
|---|---|---|---|
| `int` | `int64` | `number` | 64-bit signed (JS: double precision) |
| `float` | `float64` | `number` | |
| `bool` | `bool` | `boolean` | |
| `string` | `string` | `string` | `len` = UTF-8 bytes (Go) / UTF-16 units (JS) |
| `char` | `rune` | `number`/string | Go `println(c)` prints the code point number |
| `byte` | `byte` | `number` | |
| `any` | `any` | any value | narrowing needs explicit `as` |
| `[]T` | `[]T` | `Array` | |
| `[T N]` | `[N]T` | `Array` | slicing an array yields `[]T` |
| `map<K,V>` | `map[K]V` | plain object | JS keys are strings internally; int/float keys are converted back to numbers when iterating |
| `(A, B)` | `[]any` | `Array` | destructure only |
| `option<T>` | `*T` | value or `null` | `none` = `nil`/`null` |
| `func(A): R` | `func(A) R` | function | |
| `chan<T>` | `chan any` | `__SovaChan` | concurrency section |
| `type X` | `*X` (struct ptr) | class instance | reference semantics |
| numeric `enum` | named `int64` | `number` | |
| payload `enum` | `*struct{__ordinal,__name,...}` singletons | class instance | |
| `interface I` | Go interface | duck-typed | |
| `error` | `*sovaError{Message}` | `Error` | built-in struct, field `message` |
| generic `T` | `any` (erased) | erased | |

- RULE: No `null`. Absence is `option<T>` + `none`.
- RULE: `void` does not exist. A function with no return type and no value-returning `return` returns nothing (internally `none`).
- RULE: Nested generic closers may be written joined or separated: `option<option<int>>`, `map<string, option<int>>`, `Box<Box<Box<int>>>` and `option<option<int> >` are all valid in every type position (annotations, params, returns, fields, aliases, extern, `new T<...>(...)`, `f::<...>(...)`, `f<...>(...)`). `>>` and `>>=` remain the shift operators in expressions (`8 >> 1 == 4`, `x >>= 1`) and must be written without inner whitespace (`a > > b` is an invalid-operator error). `>=` is a single token, so put a space before `=` after a closer: `let x: Box<int> = v`, not `let x: Box<int>= v`.
- RULE: Type aliases: `using UserId = int` / `using IntBox = Box<int>` / `using T = pkg.Type`. Aliases are fully transparent (same type both ways).
- RULE: `chan<T>` is a valid type annotation everywhere (`let c: chan<int> = chan<int>(4)`, `func f(c: chan<int>)`, returns, fields). The wildcard `?` in a type annotation means `any`.
- RULE: Named tuple fields (`(x: int, y: int)`) can be read by name: `p.x`, `p.y`. An unknown field name is a type error. Tuple literals still cannot name fields, and there is no positional index access (`p[0]`). Destructuring `let a, b = pair` works as before.

#### Assignability (implicit conversions), exact compiler order

`isTypeAssignable(dst, src)` is true when any applies:

1. `dst == src`.
2. `dst` is `any` (widening).
3. `dst` or `src` is a generic type parameter (erasure: T is bidirectionally assignable).
4. `int <-> float`, `int <-> byte`.
5. `dst = option<E>`: src is `none`; or `option<E>` with identical E; or `E` (lift); or anything assignable to `E` (lift with conversion). `option<int>` -> `option<float>` is REJECTED.
6. Structurally equal tuples/structs.
7. `map<K1,V1> <- map<K2,V2>` element-wise; `[]A <- []B` if `A <- B` (e.g. `[]int` -> `[]any`, see below).
8. `interface I <- struct S` only if S declares `implements I` (nominal; structural match is NOT enough).
9. Function types with same arity: params contravariant, return covariant.
10. Tuples of equal arity, element-wise.

Additionally, at assignment, argument, and return positions, a user `cast(...)` declaration on the destination struct is inserted automatically (see Casts).

- RULE: `any -> T` is never implicit (`ERR.TYP.0001` / "use an explicit cast").
- RULE: `option<T> -> T` is never implicit; unwrap with `!`, `??`, `if x != none`, or `guard`.
- `[]T` assigned or passed to `[]any` is copied element-wise into a new `[]any` on Go (JS shares the array).

### Option Operators, Casts, Type Tests

| Form | Requires | Result | Semantics |
|---|---|---|---|
| `x!` | any | `T` if `x: option<T>`, else no-op | force unwrap; `none` -> Go nil-deref panic / JS null |
| `x ?? d` | `x: option<T>` (or `none`), `d` assignable to `T` | `T` | `d` if none |
| `x as T` | see table | `T` | never panics; zero value on failure |
| `x as? T` | same as `as` | `option<T>` | `none` on failure |
| `x instanceof T` | any | `bool` | runtime type test |

Allowed `as` conversions (else `ERR.SEM.0035`):
- identity; either side `any` (runtime assertion, zero value on mismatch);
- primitive pairs: anything -> `string`; `string` -> `int|float|bool`; `int <-> float` (truncates); `int <-> char`; `int <-> byte`;
- any pair assignable in either direction (e.g. struct -> implemented interface);
- two structs that both have a field `handle: any` (handle-wrapper rewrap, used by browser bindings).
- RULE: Casting from `option<T>` to non-option is an error (`ERR.SEM.0036`): unwrap first.
- RULE: enum -> int via `as` is rejected. User `cast` decls are NOT invoked by `as` (`2.0 as Celsius` errors); they only apply implicitly.
- Semantics: `"x" as int` -> `0`; `"x" as? int` -> `none`; `"7" as? int` -> `7`; `3.9 as int` -> `3`; `true as string` -> `"true"`; `"true" as bool` -> `true`.
- RULE: Floats in `"s" + f`, string templates and `println` use the shortest representation on both backends (`"s" + 2.0` -> `s2`, `"s" + 1.5` -> `s1.5`). `x as string` gives the same result.
- `x instanceof T` is a runtime type test on Go (type assertion on the boxed value, e.g. `a instanceof string` is `true` for `a: any = "42"`; ints in `any` are `int`, not `float`). On JS it uses `typeof`/class checks for primitives and handle-wrapper types.

### Expressions and Precedence

Precedence derived from the order of `expr` alternatives in `Sova.g4` (ANTLR: earlier = binds tighter). Binary operators are left-associative, including `?:`.

| Lvl | Operators / forms | Notes |
|---|---|---|
| 1 | literals, `ID`, `(e)`, `id<T>(args)`, `when`, `func(...) {...}`, `new T(...)`, `chan<T>(n)`, `@` | primary |
| 2 | `e::<T,...>(args)`, `e(args)`, `e.f`, `e[a:b]`, `e[i]` | postfix |
| 3 | prefix `+ - ~ !`, prefix `++ --` | |
| 4 | postfix `++ --`, postfix `!` (unwrap) | |
| 5 | `as T`, `as? T`, `instanceof T` | `"n=" + x as string` == `"n=" + (x as string)` |
| 6 | `a..b`, `a..b(step)` | binds tighter than arithmetic |
| 7 | `* / %` | |
| 8 | `+ -` | |
| 9 | `<< >>` | |
| 10 | `< <= > >=` | |
| 11 | `== !=` | |
| 12 | `&` | |
| 13 | `^` | |
| 14 | `\|` | |
| 15 | `&&` | |
| 16 | `\|\|` | |
| 17 | `??` | LOWER than `==`: write `(x ?? 0) == 42` |
| 18 | `c ? a : b` | left-assoc: parenthesize nested else-chains |

- RULE: `a ? b : c ? d : e` parses as `(a ? b : c) ? d : e`. Write `a ? b : (c ? d : e)`.
- RULE: `x ?? 0 == 0` parses as `x ?? (0 == 0)`. Always parenthesize `??` inside comparisons/arithmetic.
- RULE: As an expression, `0..n - 1` is `(0..n) - 1` (error). Write `0..(n - 1)`. (The `for i in a..b` statement form has its own grammar and accepts `0..n - 1`.)

Operator typing (from `synthesizeBinaryExprType`):

| Op | Operands | Result |
|---|---|---|
| `+` | either side `string` | `string` (other side stringified) |
| `+` | `[]A + []B` (assignable elems) | the wider slice (concatenation) |
| `+ - * /` | numeric (`int`,`float`,`byte`) | `float` if either is float, else `int` |
| `%` | `int % int` only | `int` |
| `& \| ^ << >>` | `int` only (not byte) | `int` |
| `&& \|\|` | `bool` | `bool` |
| `== !=` | numeric pair, or assignable either way | `bool` |
| `< <= > >=` | numeric only (NOT strings) | `bool` |
| unary `-`/`+` | `int`/`float` | same |
| `!` | `bool` | `bool` |
| `~` | `int` | `int` |
| `++`/`--` | `int`/`float` | same |
| `op` overload | left operand is a struct with `op +`, `op -`, `op *`, `op /`, `op %`, `op ==` | method return type |

- NOTE: Because of an operator-grouping bug, `a - "s"` (any of `- * /` with a string RIGHT operand) is typed `string`. Do not rely on it.
- RULE: String ordering comparisons (`"a" < "b"`) are rejected. Use `strings.compare(a, b)` from `std/strings`, for example `strings.compare(a, b) < 0`.
- RULE: `==` on structs without `op ==` is reference identity on both backends. `!=` does NOT dispatch to `op ==`.
- RULE: `int / int` truncates toward zero on both sides (`17 / 5` -> `3`, `-17 / 5` -> `-3`; JS emits `Math.trunc(a / b)`). `/=` on an int target truncates too. `%` keeps the sign of the dividend on both sides. Float division is exact.
- RULE: Float arithmetic follows IEEE-754 double semantics with rounding after every operation on both backends, including constant expressions and `const` declarations: `println(0.1 + 0.2)` prints `0.30000000000000004` and `0.1 + 0.2 == 0.3` is `false` on Go and JS.
- NOTE: Very large or very small floats print differently: Go uses exponent form (`1e+16`), JS prints `10000000000000000`.
- `~x` is bitwise NOT (Go `^x`, JS `~x`).
- RULE: Only calls, assignments, and `++`/`--` on a plain identifier are valid expression statements (`ERR.SYN.0005`). `this.n++` is NOT a statement; write `this.n += 1`.

#### Indexing and slicing

- `s[i]`: slices/arrays need `int` index -> elem; maps need key-assignable index -> value; `string[i]` -> `byte`; `any[i]` -> `any` (runtime helper for JSON-ish data).
- `e[lo:hi]`, `e[:hi]`, `e[lo:]`: `int` bounds; slice -> same slice type; array -> `[]T`; string -> `string`.
- `m.key` on `map<string, V>` (or `map<any, V>`) is sugar for `m["key"]`.
- RULE: Reading a missing key of a statically typed map gives the zero value of the value type on both sides: `0` for `int`/`float`/`byte` and numeric enums, `""` for `string`, `false` for `bool`, an empty slice or map for `[]T`/`map<K,V>`, and `none` for `option<T>`, `any`, types and functions (JS emits `(m[k] ?? zero)`). The same holds for the `m.key` sugar and for compound assignment: `m[k] += 1` on a missing key starts from the zero value. A value indexed through `any` is not covered. To tell a missing entry from a stored zero use `maps.has(m, k)` from `std/maps`.
- RULE: `str[i]` yields a `byte` number on both sides (JS emits `charCodeAt(i)`; identical to Go for ASCII, JS returns the UTF-16 code unit for non-ASCII text).

#### Calls, named args, defaults, varargs, generics

```ebnf
call    = expr "(" (arg ("," arg)*)? ")" ;
arg     = (ID ":")? expr ;                   (* named argument *)
param   = annotation* "..."? ID typeAnnot ("=" expr)? ;
```

- RULE: Positional args first, then named args (`f(1, b: 2)`); a positional after a named is an error. Each param filled once.
- RULE: Every parameter needs a type annotation (grammar requires `typeAnnot`). Defaults are any expression but cannot reference other parameters.
- RULE: Overloading by parameter list is allowed for top-level funcs, methods, and ctors. Best match wins (exact > assignable; concrete beats `any`); ties -> source order. Return type does not participate.
- RULE: Omitted arguments take the parameter's default value on both sides, for positional calls, named-argument calls and method calls. The default expression is evaluated at each call site.
- RULE: A variadic parameter `...name: T` must be the last parameter. Inside the body `name` is `[]T`. Call it with zero or more `T` arguments: `sum()`, `sum(1, 2, 3)`. Go emits a variadic signature (`name ...T`) and JS a rest parameter (`...name`).
- Generic call forms: inferred `identity(3)`; explicit `identity::<int>(3)` (turbofish, any callee expression incl. methods `xs.mapTo::<string>(...)`); `name<T>(args)` is also accepted directly after a bare identifier.

#### Ranges

- `a..b` -> `[]int` (or `[]float`), half-open `[a, b)` on both backends. `a..b(step)` sets the step (`0..10(2)` -> `0, 2, 4, 6, 8`). RULE: `b(step)` is read as the step whenever `b` is an `int` or `float` value. If `b` is a callable (`0..f(x)`), it stays a call; to call a function and step, write `0..(f(x))(step)`.

#### `when` expression

```ebnf
when = "when" expr "{" (expr ("," expr)* "=>" expr)* "_" "=>" expr "}" ;
```

```sova
func label(c: Color): string {
    return when c {
        Color.Red => "r"
        _ => "other"
    }
}
```

- RULE: The `_ =>` default arm is syntactically mandatory and must be last.
- RULE: Arms are value-equality tests against the subject (`subject == value`). `when true { n < 0 => ... }` gives condition-style matching.
- RULE: Result type = first arm's type; incompatible arms widen to `any`.
- RULE: No destructuring patterns: `some(x) =>`, `Result.Ok(v) =>` do not exist (`some` is undeclared). Match `none =>` and `_ =>` on options.
- RULE: `when` is an expression only; it is not a statement.
- RULE: Multi-value arms (`1, 2 => x`) match any listed value. The subject is evaluated exactly once on both sides, arms are tested in source order.

#### Function literals (closures)

```sova
func makeCounter(): func(): int {
    let c = 0
    return func(): int {
        c = c + 1
        return c
    }
}
```

- RULE: Syntax is `func(params): R { body }` only. Arrow lambdas `(x) => x` do NOT exist. Param types are mandatory.
- RULE: Closures capture variables by reference (mutation visible to both).
- Func types: `func(int, string): bool`, param names optional: `func(a: int): int`.

#### `new`

```ebnf
newExpr = "new" pkgIdent ("." ID)? ("<" type ("," type)* ">")? ( "(" args? ")" )? ;
```

- `new P()`, `new P` (parens optional), `new pkg.P(x: 1)`, `new Box<int>(value: 3)`, positional `new Point(2.0, 3.0)`.

#### Literals

- Array `[1, 2, 3]` -> `[]int`. Mixed element types -> `[]any`. Empty `[]` takes the expected type from context (annotation, field, param, return), else `[]any`.
- Map `{"a": 1}` -> `map<string, int>`. Empty `{}` uses context, else `map<any, any>`.
- Tuple `(1, "a")`. Trailing commas allowed in array/map/tuple literals. NOT allowed after the last enum case.
- RULE: Map literal keys are expressions on both sides: `{1: "a"}`, `{k: v}` (uses the value of the variable `k`) and `{"with space": 1}` all work. On JS the keys of a plain object are strings; `for k, v in m` converts int/float keys back to numbers.
- Tuple elements are converted to their slot type on Go (`int` literals become `int64`, `none` becomes a typed nil, plain values are wrapped for `option<T>` slots), so `return 0, err` and `let a, b = (1, 2)` destructure correctly.

### Statements

```ebnf
varDecl   = annotation* ("let" | "const") target ("," target)* "=" expr ;
target    = ID typeAnnot? | "_" ;
assign    = ID assignOp expr
          | ID ("." ID)+ assignOp expr
          | expr "[" expr "]" assignOp expr
          | (ID | "_") ("," (ID | "_"))* "=" expr ;          (* multi-assign from tuple *)
assignOp  = "=" | "+=" | "-=" | "*=" | "/=" | "%=" | "&=" | "|=" | "^=" | "<<=" | ">>=" ;
if        = "if" expr block ("else if" expr block)* ("else" block)? ;
switch    = "switch" expr "{" ("case" expr ("," expr)* ":" stmt*)* ("default" ":" stmt*)? "}" ;
for       = "for" block                                       (* infinite *)
          | "for" "let" ID typeAnnot? ("=" expr)? "," expr "," expr block
          | "for" (ID|"_") ("," (ID|"_"))* "in" expr block
          | "for" ID "in" expr ".." expr block ;
while     = "while" expr block ;
break     = "break" INT_LIT? ;     continue = "continue" INT_LIT? ;
return    = "return" (expr ("," expr)*)? ;
guard     = "guard" expr ("return" expr ("," expr)*)? ;
```

#### Variables

```sova
let a = 1                 // inferred
let b: float = 2          // int -> float
let c float = 3.0         // colon optional
const LIMIT = 10
let q, r = divmod(17, 5)  // destructure tuple
let _, r2 = divmod(9, 4)  // discard
```

- RULE: Multi-target `let` requires a tuple-typed RHS. `let a, b = 1, 2` is a syntax error; use a function returning two values.
- RULE: `let x = none` is accepted but useless; always annotate: `let x: option<int> = none`.
- RULE: Redeclaring a name in the same scope is an error (`ERR.SEM.0001`); shadowing in a nested block is allowed.
- RULE: Assigning to a `const` (`=`, compound assignment, multi-assignment, `++`/`--`) is a compile error (`ERR.SEM.0077`). Use `let` for values that change.
- RULE: A top-level `let`/`const` is usable from every file of its package regardless of file or declaration order when its type is known up front: it carries a type annotation, or its initializer is an int, float, bool or string literal or a `new T(...)` of a non-generic type of the same package. Any other unannotated initializer (a call, an arithmetic expression, a `new` of a generic or imported type) is typed only once inference reaches its declaration, so a use in an earlier file fails with "Unknown base type"; annotate such a global.
- RULE: Top-level `let`/`const` are package globals. Top-level non-declaration statements (calls, assignments, `if`, `for`, `while`, `switch`, blocks) run once at program start on both sides, in file order, after all globals are initialized and before `main` (Go: package `init`; JS: after all declarations, before the `main` call).

#### Assignment

- `x += 1`, `p.x += 3`, `this.a.b = v`, `xs[0] += 5`, `m["k"] = 1`, `a, b = (b, a)` (RHS must be a tuple).
- `x++` / `x--` are statements only on a bare identifier.

#### if / else

- RULE: Condition must be `bool` (no truthiness). Braces mandatory. `else if` must be written with exactly one space between the words.
- Flow narrowing: inside `if v != none { ... }` (and the `else` of `if v == none`) a plain local/param `v: option<T>` is typed `T`. It can be used directly in bindings, arithmetic, calls and `return` on both backends (`return v + 1`). `v!` is also allowed there. Field accesses (`this.head`) are never narrowed.

#### switch

```sova
switch n {
    case 1, 2:
        println("small")
    case 3:
        println("three")
    default:
        println("other")
}
```

- RULE: Cases compare with `==`; multiple values per case. Go semantics: no fallthrough, no `break` needed.
- RULE: Each case body is its own scope (a `let` with the same name may appear in several cases). Inside a `switch` within a loop, `break` leaves the switch and `continue` continues the loop, on both sides.

#### for / while

```sova
for { if done() { break } }              // infinite
for let i = 0, i < 3, i++ { }            // C-style: commas, `let` required
for i in 0..3 { }                        // 0,1,2 (end exclusive)
for x in xs { }                          // slice/array: element
for x, idx in xs { }                     // element, index
for k, v in m { }                        // map: key, value
for k in m { }                           // map: key
while cond { }
```

- RULE: Iterable: arrays, slices, maps, and any struct with a method `next(): option<T>` (iterator protocol; yields `T`, second var is `int` index). Strings are NOT iterable.
- RULE: Map iteration order is unspecified (random on Go).
- RULE: `for k, v, i in m` over a map binds the iteration index to `i` on both backends. Iteration order is not specified.
- `break N` / `continue N` target the N-th enclosing loop (N >= 1; 0 or negative is `ERR.SEM`).

#### return

- `return`, `return e`, `return a, b` (multiple values form a tuple: Go `[]any`, JS array).
- RULE: If no return type is declared, it is inferred from the first value `return`. A function with both `return none` and `return <T>` infers `option<T>`.
- Implicit lifts apply: `return 7` in an `option<int>` function; user `cast` decls apply at returns.

#### guard

```sova
func g(v: option<int>): int {
    guard v return 0      // exits if v is none
    let w: int = v        // v narrowed to int for the rest of the block
    return w * 2
}
func h(x: int): int {
    guard x > 0 return -1 // exits if condition is false
    return x
}
```

- RULE: `guard <bool expr> return <vals>` returns when the condition is false. `guard <optionVar> return <vals>` returns when the var is `none` and narrows it to `T` for the rest of the enclosing block. The option form only accepts a plain variable (`ERR.TYP` "Cannot unwrap non-variable option in guard statement").
- RULE: The `return` clause is optional (bare `return`).
- NOTE: `guard let x = expr return ...` (documented) does NOT exist in the grammar. Bind first: `let x = expr` then `guard x return ...`.
- RULE: After a guard on an option var, `v` is narrowed to `T` for the rest of the block and can be used directly (`return v * 2`). `v!` also gives the value.
- RULE: The option form only returns on `none`. Present values such as `0`, `""` and `false` pass the guard on both sides.

### Functions

```ebnf
funcDecl = annotation* wireSpec? "func" ID genericParams? "(" params? ")" typeAnnot? sideDecl? block ;
```

```sova
func divmod(a: int, b: int): (int, int) {
    return a / b, a % b
}

func greet(name: string, greeting: string = "Hello"): string {
    return greeting + ", " + name
}

func apply(f: func(int): int, v: int): int { return f(v) }
```

- RULE: Functions are first-class values. Nested named `func` declarations inside a body are allowed.
- RULE: Return type annotation is optional (inferred). Parameter types are mandatory.
- RULE: Every executable program needs `func main()` in the entry package.
- Multiple return = tuple return; destructure at the call site: `let q, r = divmod(17, 5)`.

### Error Handling Model

- No exceptions, no `try/catch`, no panics by design. Failure is a value.
- Built-in `error` struct with field `message: string`; construct with intrinsic `error("msg")` (Go `&sovaError{Message}` which also implements Go `error`; JS `new Error(msg)`). Helpers in `std/errors` (`wrap`, `message`, `isNone`).
- Idioms (all work on both backends):
  1. `func f(): option<T>` and handle with `??`, `!`, `if x != none`, `guard`.
  2. `func f(): (T, bool)` / `(T, error)`, e.g. `return n, true`.
  3. `func f(): (T, option<error>)` with `return 0, error("msg")` / `return v, none` and `let v, err = f(); if err != none { ... err!.message }` (documented idiom).
- A plain value passed to an `option<T>` parameter, or assigned to an `option<T>` var or field, is wrapped automatically.
- RULE: Plain values inside slice, map and tuple literals with an option element type are wrapped automatically on both backends, also when the literal is a call argument, a return value, a field assignment or nested (`let s: []option<int> = [1, none, 3]`). Each element is checked against the expected element type (`let x: []int = ["a"]` is `ERR.TYP.0001`).

### Generics

```ebnf
genericParams = "<" genericParam ("," genericParam)* ">" ;
genericParam  = ID (":" ref ("+" ref)*)? ("with" ref ("+" ref)*)? ;   (* ref = ID | ID.ID, no type args *)
```

```sova
type Box<T> {
    value: T
    func get(): T { return this.value }
}

func first<T>(xs: []T): option<T> {
    if len(xs) == 0 { return none }
    return xs[0]
}

func mapAll<T, R>(xs: []T, f: func(T): R): []R {
    let out: []R = []
    for x in xs { out = out + [f(x)] }
    return out
}
```

- Applies to: `type`, `func`, methods, `interface`. NOT to `enum` (`enum E<T>` is a syntax error) and NOT to `mixin`.
- Semantics: full erasure; every `T` is `any` in Go/JS. Type params are assignable to/from every type (no static safety inside generic code).
- Call-site inference: `T` is inferred from argument types for generic FUNCTIONS, including composite returns (`[]T`, `option<T>`, `map<K,V>`); Go inserts assertions.
- RULE: Members of generic TYPES and generic interfaces are substituted with the instance's type arguments. On `b: Box<int>`, `b.value` and `b.get()` are `int`, `b.items` is `[]int`, `b.opt` is `option<int>`, and `b.set("x")` is a type error. This also holds for nested instances (`Box<Box<int>>`), parameter and return types (`func f(b: Box<string>): string { return b.get() }`), `for x in` over a generic iterator, and methods with their own type parameters (`b.mapTo(func(x: int): string {...})` gives `Box<string>`). Type arguments are inferred from constructor arguments (`new Box(value: 3)` is `Box<int>`). If they cannot be inferred, the type stays plain `Box` and its members stay `T`. Inside the type's own body, `this.value` is `T`.
- RULE: Instances with different arguments are distinct: `Box<int>` is not assignable to `Box<string>`. Plain `Box` and instances whose arguments are still type parameters are compatible with any instance in both directions. Go code stays erased and inserts type assertions where a substituted member flows into a concrete context.
- NOTE: `implements` cannot carry type arguments, so a type implementing a generic interface is accepted for every instance of it. Type-argument count mismatches are not reported; they fall back to the plain type.
- RULE: Constraints (`<T: I + J>`, `<T with M>`, `<T: I with M>`) parse and are recorded but are NOT enforced, and do NOT enable member access: `x.name()` on `x: T` is an error ("Type T is not indexable"). STATUS: planned.
- RULE: Constraint and `implements` refs cannot carry type args: `implements Comparable<Money>` and `<T: Comparable<T>>` are syntax errors (doc examples are wrong).
- Wildcard `?` in a type annotation means `any` (see Types).

### Types (`type`)

```ebnf
typeDecl   = annotation* "type" ID genericParams? ("implements" ref ("," ref)* | "with" ref ("," ref)*)* "{" member* "}" ;
member     = field | ctor | method | castDecl ;
field      = annotation* modifier* ID typeAnnot ("=" expr)? ;
ctor       = annotation* modifier* "new" "(" params? ")" block? ;
method     = annotation* modifier* "func" (ID | "op" ("+"|"-"|"*"|"/"|"%"|"==")) genericParams? "(" params? ")" typeAnnot? block? ;
castDecl   = annotation* modifier* "cast" "(" ID typeAnnot ")" typeAnnot? block ;
modifier   = "private" | "shared" ;
```

```sova
type Point {
    x: float
    y: float = 0.0

    func len2(): float { return this.x * this.x + this.y * this.y }
    func op +(o: Point): Point { return new Point(x: this.x + o.x, y: this.y + o.y) }
}

type Counter {
    count: int

    new() { this.count = 0 }
    new(start: int) { this.count = start }

    func inc() { this.count += 1 }
    func inc(by: int) { this.count += by }
}
```

- RULE: Nominal record with reference semantics (Go `*Struct`, JS class). No inheritance (composition via mixins/interfaces only).
- RULE: If a type declares NO `new(...)` ctor and has fields, the compiler synthesizes one with one parameter per field in declaration order (mixin fields appended), each defaulting to the field default. So `new Point(x: 1.5)`, `new Point(1.5, 2.0)`, and `new Counter()` (when all fields have defaults) all work. Fields without default are required args. Private fields are also ctor params.
- RULE: Declaring any explicit `new(...)` removes the synthesized ctor. Ctors are overloadable.
- RULE: `new T()` calls an explicit zero-arg `new()` ctor (or a ctor whose params all have defaults) when one exists; its body runs on both backends.
- RULE: Inside methods/ctors use `this.field` / `this.method()`, or the bare field or method name. Bare names work in every file side, including `shared` files.
- RULE: An empty array `[]` or map `{}` used as the default of a typed field or parameter takes the declared type (`items: []string = []` emits `[]string{}` on Go).
- RULE: `private` field: accessible only via `this.` inside the type's own methods (`ERR.SEM.0038`). `private` on methods is accepted.
- RULE: `shared` modifier on members of a one-sided type opts the member into both backends (see Sides section).
- RULE: A method without a body is only meaningful in `extern` blocks.
- Default members: every type gets `toString(): string` (format `Type{f: v, ...}`) and `hashCode(): int` (DJB2 over the repr on Go; different value on JS) unless user-defined. User `toString` overrides it.
- RULE: `"s" + obj`, string templates, `print(obj)` and `println(obj)` use the type's `toString()` (user-defined or the default `Type{f: v, ...}`) on both backends. Go types get a `String()` method that delegates to it.
- Operator overloading: `func op +(other: T): R` etc. Dispatched only when the LEFT operand is the struct type. Supported: `+ - * / % ==`. No `!=`, `<`, unary, or index overloads.

### Casts (`cast` declarations)

```sova
type Celsius {
    deg: float
    cast(f: float): Celsius { return new Celsius(deg: f) }
}

let t: Celsius = 21.5    // implicit: calls the cast
```

- RULE: `cast(p: Src): Self { ... }` makes `Src -> Self` implicit at assignment, argument, and return positions. It is static (no `this`). Multiple casts per type allowed.
- RULE: Not triggered by `as` (explicit `21.5 as Celsius` is an error).
- Typical use: library wrappers accepting literals, e.g. `let xs: List<int> = [1, 2, 3]`.

### Interfaces

```ebnf
interfaceDecl = "interface" ID genericParams? "{" ( modifier* "func" ID "(" params? ")" typeAnnot? )* "}" ;
```

```sova
interface Shape {
    func area(): float
}

type Square implements Shape with HasId {
    side: float
    shared func area(): float { return this.side * this.side }
}

func describe(s: Shape): string { return "area=" + (s.area() as string) }
```

- RULE: Signatures only. Conformance is nominal and checked: missing method -> `ERR.SEM.0008`; mismatched signature -> `ERR.SEM.0009`.
- RULE: A struct converts to an interface only if it lists it in `implements` (multiple: `implements A, B`). Order of `implements` and `with` clauses is free.
- RULE: An interface method marked `shared`, or ANY method of an interface declared in an `on shared` file, requires the implementing method to be marked `shared` (`ERR.SEM.0047`), even when the implementing type is itself in a shared file.
- Dynamic dispatch through interface values; `[]Shape` slices work.

### Mixins

```sova
mixin HasId {
    id: int = 0
}

type User with HasId {
    name: string = ""
}
```

- RULE: `mixin M { fields and methods }` is inlined (deep-cloned) into every type listing it in `with M, N`. Members keep `private`/`shared` modifiers. Field name clash with differing types -> `ERR.SEM` (mixin field type conflict). Unknown mixin -> `mixin '%s' is not declared`.
- No ctors, casts, or generics in mixins. Not a type: cannot annotate a variable as `HasId`.
- Built-in mixin `Composable` (from `std/__globals__`) adds `children: []any` (UI frameworks).

### Enums

```ebnf
enumDecl  = "enum" ID ( "(" ID typeAnnot ("=" expr)? ("," ...)* ")" )? "{" (case ("," case)*)? enumMethod* "}" ;
case      = ID ( "(" (expr ("," expr)*)? ")" )? ("=" INT_LIT)? ;
enumMethod= "func" ID "(" params? ")" typeAnnot? block ;
```

```sova
enum Color { Red, Green, Blue }
enum Flags { A = 1, B, C = 10, D }          // values 1, 2, 10, 11

enum Planet(mass: float, label: string = "?") {
    Mercury(0.33, "m"),
    Venus(4.87)
}
```

- RULE: Two kinds. Numeric enum (no payload list): cases are named ints, auto-increment from previous (start 0); `= INT` sets a value. Payload enum: ONE field list declared on the enum header (Java style); every case passes positional args matching that list; fields may have defaults. Per-case variant shapes do not exist.
- RULE: No trailing comma after the last case. Methods follow the case list (no separator needed). `this` is the case value.
- Access: `Color.Red`, `Planet.Venus.label`, `p.mass`, `p.someMethod()`. Equality `==` compares identity of the case.
- Lowering: numeric -> Go named `int64` consts / JS numbers. Payload -> singleton instances with hidden `__ordinal` (declaration index) and `__name`; Go also emits `<Enum>Values` slice.
- NOTE: The docs' `enum Result<T, E> { Ok(T), Err(E) }`, per-variant payloads, enum-level shared fields, and `when` payload destructuring are NOT implemented (syntax errors). `as int`, `values()`, ordinal/name accessors are not exposed in Sova. STATUS: planned.
- Enum methods work on both numeric and payload enums (`Planet.Venus.heavy()`, `p.heavy()`). Go emits them under their source names with a value receiver for numeric enums.

### Builtins

Injected into every non-std package root scope (from `std/__globals__.sova` and `internal/services/compiler/builtin_funcs.go`):

| Builtin | Signature | Go | JS |
|---|---|---|---|
| `print` | `(msg: any)` | `fmt.Print` (no newline) | `__sovaPrint`: `process.stdout.write` on Node (no newline); in browsers the text is buffered and flushed by the next `println` |
| `println` | `(msg: any)` | `fmt.Println` | `__sovaPrintln`: `console.log` of the value formatted like Go: `none` -> `<nil>`, arrays `[1 2 3]`, plain maps `map[k:v ...]` (sorted keys), errors print their message, Sova types use `toString()`. Opaque host objects (DOM nodes and similar) are passed to `console.log` unformatted. |
| `len` | `(x: any): int` | `int64(len(x))` | `.length`/`.size`/key count |
| `error` | `(msg: string): error` | `&sovaError{Message}` | `new Error(msg)` |
| `after` | `(ms: int): chan<none>` | one-shot timer chan | timer chan |
| `every` | `(ms: int): chan<none>` | ticker chan | interval chan |
| `error` type | struct `{ message: string }` | `*sovaError` | `Error` |
| `Composable` | mixin `{ children: []any = [] }` | | |

- RULE: `print`/`println` take exactly one argument; build strings with `+` or templates.
- RULE: On both backends, `print`/`println` format Sova types with `toString()` and floats in shortest form (`1.5`, `2`).
- RULE: `print`/`println`, `"s" + x` and string templates print a present option as its value, formatted like a plain value of `T` (including `toString()`, shortest floats, slices and maps), and print `none` as `<nil>` on both backends, also when options are nested in slices, maps, tuples or `any`.
- `len` works on strings, arrays, slices, maps, channels.
- No `some`, `panic`, `typeof`, `sizeof`, `append`, `copy`, `delete` builtins. Append via `xs = xs + [v]`.
- Channel methods (`send`, `recv`, `close`), `go`, `defer`, `select`: Concurrency section.

### Annotations (syntax only)

```ebnf
annotation = "@" ID ( "(" ( (ID ":")? expr ("," ...)* )? ")" )? ;
```

Allowed before `let/const`, `func`, `type`, fields, ctors, methods, casts, params. Arguments must be compile-time constants. Semantics (`@reactive`, `@structTag`, `@embed`, `@asset`, user `synth`s) are specified in their own sections. Bare `@` as an expression is the wire session (backend only; outside a wired body it is `sessions.current()`).

### Docs vs Compiler Discrepancies (summary)

| Docs claim | Compiler reality |
|---|---|
| Lambdas `(x) => x > 0` | Not in grammar; use `func(x: int): bool { ... }` |
| `guard let x = e return v` | Not in grammar; `let x = e` then `guard x return v` |
| `when` arms `some(u) =>`, `Result.Ok(v) =>` | No patterns; `some` undeclared |
| `when` may omit `_` if exhaustive | `_ =>` default is mandatory |
| Generic/variant enums `enum Result<T,E> { Ok(T) }` | Only numeric or header-payload enums |
| `implements Comparable<Money>`, `<T: Comparable<T>>` | Type args not allowed in those refs |
| Constraints usable for member calls | Not enforced and give no member access |
| `string(value)` conversion | Use `value as string` |
| C-style `for let i = 0; i < n; i++` | Separators are `,` |
| Option "never unwrapped unsafely" (design notes) | Postfix `!` force-unwrap exists |

## Sides and Wiring

Source of truth: compiler (`sova/Sova.g4`, `internal/ir/visitor.go`, `internal/passes/pass_analyze_wire.go`, `pass_check_sides.go`, `pass_check_imports.go`, `internal/codegen/golang/emitter.go`, `internal/codegen/javascript/emitter_stmts.go`). Each behavior below was checked with `sova check` / `sova compile` + `go build` / `node --check` on scratch files. Where the docs disagree with the compiler, the docs are wrong, and this section says so in a `NOTE:`.

### Side declaration

```ebnf
fileHeader   ::= packageDecl? sideDecl | sideDecl? packageDecl      (* either order *)
sideDecl     ::= "on" side
side         ::= "frontend" | "backend" ( "(" ID ")" )? | "shared" | "test" | "synth"
funcDeclStmt ::= annotation* wireSpec? "func" name generics? "(" params? ")" typeAnnot? sideDecl? block
```

| Side | Emitted to | Purpose |
|---|---|---|
| `backend` | Go binary only | Server code. Hosts the wired funcs and vars that the frontend calls. |
| `frontend` | JS bundle only | Browser code. Hosts the wired funcs that the backend pushes to over WS. |
| `shared` | Go and JS | Code both sides can use. This is the DEFAULT when `on` is omitted. |
| `test` | test harness | `.test.sova` files; `asSession` blocks are allowed here. |
| `synth` | compile time | Custom-annotation (synth) declarations. |

- RULE: There is one side per file. A per-declaration override exists for funcs only: `func now(): int on backend { ... }`. The side goes after the return type and before the body. `let`, `const` and `type` have no per-declaration side.
- RULE: Within a type in a one-sided file, prefix a member with `shared` (field, method, `new`, `cast`) to emit that member on the other side too. Shared field and signature types must be transferable (see Serialization). Shared bodies may reference only `this`, its shared members, params and locals, and symbols from `on shared` packages. Errors: ERR.SEM.0041-0047.
- RULE: In an `on shared` file every member of a type counts as shared, so method bodies may use any field or method of the type, with or without `this.`.
- STATUS: planned. `on backend(name)` (multiple named backends) parses and the name is stored, but nothing reads it. It behaves exactly like `on backend`.

### Import rules (pass check_imports, ERR.SEM.0034)

| Importer file side | May import package side |
|---|---|
| `shared` (or no side) | `shared` only |
| `backend` | `shared`, `backend` |
| `frontend` | `shared`, `frontend` |
| `test`, `synth` | anything |

A package's effective side:
- It is `shared` if any of its files is `shared` or has no side.
- It is `shared` if it declares ANY wired symbol.
- It is `shared` if it mixes frontend and backend files.
- Otherwise it is the single side its files share.

So a frontend file can `import "app/backend"` whenever that package contains at least one `wire` declaration.

### Cross-side references (pass check_sides, ERR.SEM.0074)

- RULE: In a `frontend` or `backend` file, referencing a func or var whose effective side is the opposite side is an error unless that declaration is wired: `'internalOnly' is declared on the backend and cannot be used from a frontend file unless it is wired`.
- RULE: Wiring is the ONLY way to cross from frontend to backend or back. Shared files are not checked by this pass. Do not rely on that hole.
- RULE: `@` (session) in a frontend file gives ERR.SEM.0017.

### `wire` syntax

```ebnf
wireSpec        ::= "wire" ( ":" RULESET_ID )? wireOptions?
wireOptions     ::= "(" wireOption ( "," wireOption )* ")"
wireOption      ::= ID ":" ( wireRoleSet | expr )
wireRoleSet     ::= "{" ( ID | "any" ) ":" expr "}"
wireRulesetStmt ::= "wire" "ruleset" ID wireOptions?
wireGroupStmt   ::= wireSpec "{" stmt* "}"
(* wireSpec may prefix funcDeclStmt and varDeclStmt (let/const) *)
```

- Option values must be literals: string, int (a leading `-` is allowed), bool, an array of string literals, or for `authz` the role-set form `{ all: [...] }` / `{ any: [...] }`. A value of the wrong kind (an identifier, a call, a const name, a non-string array element) is ERR.SEM.0076.
- An unknown option name (for example `authN`) is ERR.SEM.0075. Known names: `authn`, `authz`, `buffer`, `maxBody`, `method`, `path`, `transport`. Options inside rulesets and groups are checked too; each source location is reported once.
- `wire` cannot decorate type methods, types, or `extern`s.

### Wire options (complete list read by the compiler)

| Option | Type | Default | Applies to | Effect |
|---|---|---|---|---|
| `authn` | bool | `true` | backend func, wired var | If `true`, the handler returns 401 `{value:null,state:1}` unless the session is authenticated (`@.authenticate` was called earlier). |
| `authz` | []string, `{ all: []string }` or `{ any: []string }` | `[]` | backend func, wired var | Required roles. A plain array or `{ any: [...] }` passes if the session has AT LEAST ONE listed role. `{ all: [...] }` requires every listed role. Failure returns 403 `state:2`. Checked AFTER authn. |
| `method` | string | derived from the name (see Routes) | backend func, wired var (default `GET`) | HTTP method. Uppercased. Any string is accepted; GET/POST/PUT/PATCH/DELETE are meaningful. |
| `path` | string | `/api/<pkg path>/<kebab resource>[/:arg...]` | backend func, wired var | Full route. `:name` placeholders bind params. Use `@path` params or params with the same name. |
| `transport` | string | backend `"http"`, frontend `"ws"` | funcs only | Backend: `http`, `ws`, `raw`. Frontend: `ws`, `sse`. Anything else is ERR.SEM.0022. A transport not allowed for that side is ERR.SEM.0023. |
| `maxBody` | int | `1048576` | backend func with a JSON body | `http.MaxBytesReader` limit in bytes. A negative value gives the default. `0` disables the limit. |
| `buffer` | bool or int | off | frontend void wire funcs | While the target session is disconnected, calls are queued (up to N; `true` means 100) and flushed on reconnect. Without it, the push is dropped. |

- NOTE: `transport: "sse"` is accepted on frontend wires as an alias: the push still travels over the shared WebSocket, exactly like `ws`.

### Rulesets and groups

```sova
wire ruleset adminOnly(authn: true, authz: ["admin"])

wire:adminOnly func banUser(id: string): bool { return true }

wire(authz: ["staff"]) {
    func listReports(): []string { return [] }
    wire(authz: ["auditor"]) func getAudit(id: string): string { return id }
}
```

- RULE: Rulesets are global to the build: every `wire ruleset` in every package goes into one name table. An unknown name is ERR.SEM.0019. A ruleset may be declared in any file, including shared ones.
- RULE: How options combine for `wire:R(opts)`: explicit `opts` win, and the ruleset fills only the keys that are missing.
- RULE: A group `wire(opts) { ... }` is flattened at parse time. Every `func`, `let` and `const` inside becomes wired. Options on the inner declaration win, and the group fills the missing keys. Inside a group, inner declarations need no `wire` keyword.
- RULE: `wire:R(opts) { ... }` (a ruleset on a group) applies `R` to every inner declaration. Precedence, strongest first: options on the inner declaration, options on the group, the inner declaration's own ruleset, the group's ruleset (inner groups before outer groups).

### Wired function placement

| Declared in | Called from | Transport | Call form |
|---|---|---|---|
| backend file (or `on backend` func) | frontend | HTTP fetch (default) or WS | `let v, st = pkg.f(args)` |
| frontend file | backend, via a session handle only | WebSocket `/__sova/ws` | `@.f(args)`, `s.f(args)`, `sessions.broadcast().f(args)` |
| shared | - | - | ERR.SEM.0013 (`wire` on shared is forbidden) |

### Calling a backend wire from the frontend

- RULE: The type of a wired func `wire func f(P...): T` at the call site is `async func(P...): (value: T, state: WireState)`. Always destructure: `let v, st = backend.f(x)`. Use `_` to discard. A bare statement call `backend.f(x)` is allowed.
- RULE: There is no `await` keyword. The call compiles to `await stub(...)`, and the pass `propagate_async` makes every caller transitively async. A wire call in a top-level initializer or top-level statement gives ERR.SEM.0012 (`async function call cannot be lifted in this context`). Call wires from `main()` or from functions.
- RULE: `WireState` is a numeric enum: `Ok=0, Unauthorized=1, Forbidden=2, NotFound=3, Error=4`. It is a global: the unqualified name `WireState` resolves in every file (declared in `std/__globals__`), and `pkg.WireState` works through any imported package of a wired build. The frontend bundle defines `const WireState = Object.freeze({...})`. Comparing with an int literal is a type error.
- RULE: `WireState` works in every build, including backend builds without any wire (Go always emits the enum).
- RULE: Class-typed results are revived on the frontend, so methods work (`u.display()`). This applies recursively through slices, options, maps and tuples. The type must exist on the frontend: an `on shared` type, or `shared` members on a one-sided type.

```sova
package app/frontend on frontend

import "app/backend"

func main() {
    let todos, state = backend.listTodos()
    if state == backend.WireState.Ok {
        println(len(todos))
    }
    let t, _ = backend.getTodo(3)
    println(t.text)
}
```

- RULE: Calling a backend wired func from BACKEND code (e.g. `let ok, st = login("x")` inside another func) invokes the implementation directly. Inside a wired body it passes the same session; elsewhere it passes the current session (`sessions.current()` semantics, which turns on the session manager). The result has the same `(value, state)` tuple type as on the frontend; `state` is always `WireState.Ok` because authn and authz are not re-checked.

### Generated HTTP shape (transport `http`, default)

Route derivation (when there is no `path` option). Rules are tried in this order. A prefix only matches if it is followed by an uppercase letter.

| Name prefix | Method | Resource | Plural |
|---|---|---|---|
| `findAll` | GET | rest of the name | yes |
| `list` | GET | rest | yes |
| `fetch`, `find`, `get` | GET | rest | no |
| `create`, `add` | POST | rest | no |
| `update`, `set` | PUT | rest | no |
| `patch`, `edit` | PATCH | rest | no |
| `delete`, `remove` | DELETE | rest | no |
| anything else | POST | whole name | no |

How the path is built:
1. Start from `"/api/" + pkgPath + "/" + kebab(resource)`. Pluralization (only for plural GET) adds `s`, or turns `y` into `ies`, unless the word already ends in `s`.
2. Then append `"/:" + p` for each path-bound parameter.
3. With no annotation, a param is path-bound iff its name is `id`, `key`, `slug` or `name`.

Examples (package `app/backend`):

| Declaration | Route |
|---|---|
| `listTodos()` | `GET /api/app/backend/todos` |
| `getTodo(id: int)` | `GET /api/app/backend/todo/:id` |
| `getUserById(id: string)` | `GET /api/app/backend/user-by-id/:id` |
| `addTodo(text: string)` | `POST /api/app/backend/todo` |
| `login(name: string)` | `POST /api/app/backend/login/:name` (the name `name` is path-bound) |
| `whoAmI()` | `POST /api/app/backend/who-am-i` |
| `wire let counter: int` | `GET /api/app/backend/counter` |

- NOTE: The docs claim `getUserById -> /user/:id`, a JSON-RPC `/__wire/<name>` endpoint, and that HTTP shape is opt-in. All three are wrong. Every http wire is REST-shaped as described above.
- RULE: Two backend wires (funcs or vars) with the same METHOD + path give ERR.SEM.0015.

Parameter binding:

| Binding | Source on the server | Frontend stub |
|---|---|---|
| `@path("n")?` | `r.PathValue(n)` | substituted into the URL with `encodeURIComponent` (JSON first for complex types) |
| `@query("n")?` | URL query `n` | `URLSearchParams` (JSON for complex types) |
| `@header("n")?` | request header `n` | `headers[n]` (JSON for complex types) |
| `@cookie("n")?` | cookie `n` | omitted (the browser sends cookies) |
| `@body("n")?` | JSON body field `n` | `body[n]` |
| no annotation, method GET or DELETE | query (path if the name is id/key/slug/name) | query |
| no annotation, any other method | JSON body object keyed by param name | body |

- RULE: The optional name argument is folded like other annotation arguments (string literal, const name, `+` concatenation). `@query("term") q` reads the query parameter `term`. A non-constant argument is ERR.SEM.0029.
- RULE: At most one binding annotation per param. Two different ones give ERR.SEM.0027. A `@path` param whose name is not a `:placeholder` in an explicit `path` gives ERR.SEM.0028.
- RULE: Path, query, header and cookie values of type `string`, `int`, `float` and `bool` are sent as plain strings. Unparsable numbers become 0. Struct, slice, array, map, option, tuple and enum params bound to the path, query or a header (for example a name-derived GET such as `findItems(f: Filter)`) are sent as `JSON.stringify(value)` by the frontend stub and decoded with `json.Unmarshal` by the handler. A missing or invalid value decodes to the zero value.
- Request: `Content-Type: application/json`, `credentials: 'include'`, header `X-Sova-Wire-Trace: <uuid>`. The base URL is `process.env.WIRE_BACKEND || window.WIRE_BACKEND || window.location.origin`.

Responses written by the backend:

| Case | Status | Body |
|---|---|---|
| Success | 200 | `{"value": <T or null>, "state": 0}` |
| `authn` fails | 401 | `{"value": null, "state": 1}` |
| `authz` fails | 403 | `{"value": null, "state": 2}` |
| Bad JSON body, bad field, or body over `maxBody` | 400 | `{"error": "...", "value": null, "state": 4}` |
| No route | 404 | Go mux default (in prod, non-`/api/` paths get `index.html`) |
| Panic in handler | connection aborted | No `recover`. The frontend `fetch` rejects and the exception propagates to the caller. |

Frontend stub result: if `!res.ok`, it returns `[null-revived value, state]` where the state is 401 -> 1, 403 -> 2, 404 -> 3, anything else -> 4. Otherwise it returns `[revive(data.value), data.state]`.

Typed responses: wires returning a `std/http` type (backend import `"std/http"`):

| Return type | Server writes | Frontend stub value (1st tuple elem) |
|---|---|---|
| `http.Redirect` (`redirectTo(url)`, `redirectWithStatus(url, code)`; `.setCookie(n, v, opts)`, `.clearCookie(n)`) | `Location`, status (default 302), Set-Cookie | `{location, status}`; fetch uses `redirect: 'manual'` |
| `http.Html` (`html(body)`, `htmlWithStatus(body, code)`) | `text/html; charset=utf-8` | `{body, status}` |
| `http.File` (`file(data, filename, contentType)`, `fileInline(data, contentType)`) | Content-Type, Content-Disposition attachment or inline | `{data: Blob, filename, contentType, status}` |
| `http.Status<T>` (fields `body`, `status`, `.setHeader`, `.setCookie`) | JSON `{value: body, state: 0}` with a custom status | `{body: T, status}` |

`http.cookieOptions(httpOnly, secure, sameSite, path, maxAge)` builds `CookieOpts`.

```sova
package shape on backend

import "std/http"

wire(authn: false, method: "GET", path: "/login/callback")
func callback(@query code: string, @query("st") state: string, @cookie oauthState: string): http.Redirect {
    if state != oauthState {
        return http.redirectTo("/login?error=state")
    }
    @.authenticate(code, {})
    return http.redirectTo("/app").clearCookie("oauthState")
}

wire(method: "POST", path: "/users/:id/avatar")
func setAvatar(@path id: string, @header("X-Token") token: string, url: string): bool {
    return true
}
```

### Raw HTTP wires (`transport: "raw"`)

```sova
wire(transport: "raw", method: "POST", path: "/hooks/stripe")
func stripeHook(req: http.Request, res: http.Response) {
    if req.body() == "" {
        res.setStatus(400)
        return
    }
    res.writeText("ok")
}
```

- RULE: A raw wire takes exactly 2 params, `http.Request` then `http.Response` (ERR.SEM.0024 / 0025), and has no return value (ERR.SEM.0026).
- RULE: There is no JSON envelope and no frontend stub. `authn` and `authz` are NOT enforced. Method and path follow the same derivation as other wires.
- `req`: `query(n)`, `queryAll(n)`, `cookie(n)`, `header(n)`, `method()`, `path()`, `body()`, `bodyBytes()`, `pathValue(n)`.
- `res`: `setStatus(c)`, `setHeader(n, v)`, `setHeaderReplace(n, v)`, `setCookie(n, v, maxAge, httpOnly, secure, sameSite, path)`, `writeText`, `writeHtml`, `writeJson`, `writeBytes`, `redirect(url, status)`.
- Each method also exists as a free function: `http.query(req, n)` and so on.
- NOTE: The docs say `@` is unavailable in raw wires. In fact, a raw wire whose body uses `@` gets the session loaded (and turns on the session manager). Session changes are NOT saved back to the cookie.
- Runtime registration: `http.addCustomWireHandler(path: string, handler: func(Request, Response)): option<error>`. It must be called before the server starts (i.e. inside `main()`). First registration wins.

### Wired state (`wire let` / `wire const`)

- RULE: A wired var needs an explicit type annotation (ERR.SEM.0018).
- RULE: Its route is `GET /api/<pkg>/<kebab(name)>`. `authn`, `authz`, `method` and `path` apply.
- RULE: `@reactive` on a `wire const` (or any other `const`) is ERR.SEM.0020.

| Form | Backend semantics | Frontend semantics |
|---|---|---|
| `wire const x: T = e` / `wire let x: T = e` | Typed `T`. A real Go var initialized with `e`; the GET handler returns its current value. | Typed `T`. Every read is an async GET (`await x()` in JS), so the enclosing function becomes async and a top-level read is ERR.SEM.0012. A `wire const` caches the first successful value; a `wire let` fetches on every read. A failed fetch (401, 403, network) yields the zero value of `T` (null for objects). |
| `@reactive wire let x: T = e` | Real Go var. Every assignment broadcasts `{op:"var"}` to all connected WS sessions. | Reactive cell. The initial value is fetched by GET, then updated on push. Reads (`x` or `pkg.x`) yield the value and, inside a Strix `view()`, `effect` or `computed`, subscribe. |

- NOTE: The docs say `wire(transport: "ws") let` broadcasts. It does not: `transport` is ignored on vars, and only `@reactive` broadcasts.

```sova
package game on backend

@reactive wire let ticks: int = 0

wire(authn: false) func tick() {
    ticks = ticks + 1
}
```

### Serialization (transferable types, ERR.SEM.0014)

- Transferable:
  - `int`, `float`, `bool`, `string`, `char`, `byte`, `any`, `none`
  - `option<T>`, `[]T`, `[N]T`, `map<K,V>` and tuples of transferable types
  - any `type` (struct) or `enum`
- Not transferable: interfaces, function types, channels, type parameters.
- Encoding is JSON (Go `encoding/json` with generated tags; JS `JSON.stringify` plus `__sovaReify`). Values of type `any` are not revived.

### Frontend wires (backend-to-client push)

```sova
package app/frontend on frontend

wire func notify(msg: string) {
    println(msg)
}

wire(buffer: 10) func toast(msg: string) {
    println(msg)
}

wire func ask(q: string): string {
    return "answer"
}
```

```sova
package app/backend on backend

import "app/frontend"
import "sessions"

wire func ping(): string {
    @.notify("hi")
    let a = @.ask("q?")
    sessions.broadcast().toRoom("lobby").notify("joined")
    return a
}
```

- RULE: Every frontend wire `f` becomes a method on `sessions.Session` and on `sessions.Broadcast`.
- RULE: Call a frontend wire only through a session handle. A bare call is ERR.SEM.0021.
- Calling a void frontend wire is fire-and-forget. If the session is disconnected, the call is dropped, unless `buffer` is set.
- Calling a non-void frontend wire returns `T` directly (NOT a tuple). It BLOCKS the goroutine until the client replies, with no timeout. If the session is not connected, or the client throws, the result is the zero value.
- Frontend wires turn on the session manager and the WS endpoint `/__sova/ws`. The client auto-connects on DOMContentLoaded and reconnects with backoff (1s doubling, max 30s). `rpc.onConnect`, `rpc.onDisconnect` and `rpc.isConnected` expose the connection state to frontend code.

### Backend wires over WebSocket (`transport: "ws"`)

The HTTP route is still registered. The frontend stub sends `{op:"call", id, fn, args}` over the shared socket and gets back `(value, state)`. If the socket is not open, it immediately returns `(null, Error)`. authn and authz are checked the same way.

## Sessions

### The `@` expression

- `@` has type `sessions.Session`, the current request's session.
- RULE: Inside a backend wired function body (including raw wires and closures inside it), `@` is the request's session.
- RULE: Anywhere else on the backend (helpers, type methods, `main`, top-level initializers), `@` means `sessions.current()`: the session of the wired call running on the current goroutine, or a fresh empty session when there is none (for example in `main` or in a goroutine started with `go`). Such a use turns on the session manager.
  - In a frontend file it is ERR.SEM.0017.
  - In a build with no wires at all it is ERR.SEM.0016.

### `sessions.Session` (built-in package `"sessions"`)

| Member | Type | Notes |
|---|---|---|
| `id` | string | Server id (hex). Empty in stateless mode. |
| `user` | any | Set by `authenticate`. Cast it: `@.user as string`. |
| `roles` | []string | |
| `claims` | map<string, any> | |
| `rooms` | []string | |
| `connectedAt` | int | Unix seconds. |
| `isConnected` | bool | True while a WS is attached. |
| `authenticate(user: any, claims: map<string, any>)` | none | Both args are REQUIRED and positional. Sets `auth = true`. Roles are not set here. |
| `logout()` | none | Clears user, auth, roles, claims and rooms. |
| `addRoles(r: []string)`, `removeRoles(r)`, `setRoles(r)`, `clearRoles()` | none | |
| `hasRole(role: string)` | bool | |
| `isAuthenticated()` | bool | |
| `join(room)`, `leave(room)` | none | Fire the `onRoomJoin` / `onRoomLeave` hooks. |
| `inRoom(room)` | bool | |
| `<frontendWire>(args)` | per wire | Push to this client (see Frontend wires). |

Package functions:
- `all(): []Session`
- `byId(id: string): option<Session>`
- `firstByUser(user: any): option<Session>`
- `allByUser(user: any): []Session`
- `current(): Session`
- `broadcast(): Broadcast`
- `onConnect(fn: func(Session))`
- `onDisconnect(fn: func(Session))`
- `onRoomJoin(fn: func(Session, string))`
- `onRoomLeave(fn: func(Session, string))`

`Broadcast` has `toRoom(room: string): Broadcast`, `filter(pred: func(Session): bool): Broadcast`, plus one method per frontend wire.

- NOTE: The docs show `@.authenticate(userId: ..., roles: [...])` and `broadcast().to(room)`. Both are wrong. Use `@.authenticate(user, claims)` then `@.addRoles([...])`, and `.toRoom(room)`.

### Login and logout pattern

```sova
package app/backend on backend

wire(authn: false) func login(user: string, password: string): bool {
    @.authenticate(user, {"plan": "free"})
    @.addRoles(["user"])
    @.join("lobby")
    return true
}

wire func me(): string {
    return @.user as string
}

wire func logout() {
    @.logout()
}
```

### Session storage modes (cookie `sova_session`, Path=/, HttpOnly, SameSite=Lax)

The cookie is ALWAYS HMAC-SHA256 signed with the session secret. There is no unsigned mode.

The session manager is enabled if ANY of these is true:
- a frontend wire exists
- a backend wire uses `transport` `ws` or `sse`
- any non-const `wire let` exists
- any `@reactive wire let` exists
- a raw wire uses `@`
- `@` is used outside a wired function body in a backend or shared file
- a backend wired func is called from backend or shared code outside a wired function body
- any `sessions.<fn>` call from the `sessions` free-function list appears
- test mode is on

| Mode | When | Cookie content | Notes |
|---|---|---|---|
| Manager | any of the conditions above | `<id>.<HMAC-SHA256(id)>` | Sessions live in an in-memory registry: lost on restart, single instance only. On WS disconnect, the session is purged after a grace period (`[wire] session_grace_seconds` / `WIRE_SESSION_GRACE`, default 5 s). |
| Stateless | none of the above | `<base64url(session JSON)>.<base64url(HMAC-SHA256(payload))>` | The whole session (user, auth, roles, claims, rooms) lives in the signed cookie, so it survives restarts and works across instances. A cookie with a missing or wrong signature is ignored (anonymous session). There is no expiry or server-side revocation: logout overwrites the cookie, but a copied old cookie stays valid until the secret changes. |

- Secret lookup order (both modes): `WIRE_SESSION_SECRET` env, then `[wire] session_secret` (compiled into the binary as a literal), then an insecure dev fallback (logs a warning).
- The session is saved (Set-Cookie) after every non-raw wired call. A session gets its id on its first save after `authenticate`, or at WS connect.
- `SOVA_TEST_BYPASS_AUTH=1` makes every request use one authenticated test session.

### `asSession` (test side)

```ebnf
asSessionStmt ::= "asSession" ( "(" STRING_LITERAL? ")" )? block
```

In Go test builds, it switches the current session to a named test session (`""` means anonymous) for the duration of the block, then restores the previous one. In JS it is a plain IIFE with no session switching. Use it only in `on test` files.

### Frontend wire hooks (`import "std/rpc"`, frontend only)

- `rpc.onBeforeCall(fn: func(WireContext)): func()`
- `rpc.onUnauthorized(fn: func(WireContext): bool): func()`. Returning `true` retries the call once.
- `rpc.setHeader(ctx, n, v)`, `rpc.getHeader(ctx, n)`, `rpc.removeHeader(ctx, n)`
- `rpc.abort(ctx)`. The call then resolves as 401.
- `rpc.fnName(ctx)`, `rpc.method(ctx)`, `rpc.url(ctx)`
- `rpc.onServerVar(name, fn: func(any))`
- `rpc.onConnect(fn: func(bool)): func()`. Runs every time the WS connection opens. The argument is `false` for the first connection of the page and `true` for every reconnect.
- `rpc.onDisconnect(fn: func()): func()`. Runs when an open WS connection closes. It does not run for an attempt that never opened.
- `rpc.isConnected(): bool`
- RULE: After a reconnect the backend may hold a NEW session for the client: the registry is in memory, so a restart or an expired grace period drops the old one together with its rooms. Rejoin rooms and reload state in `rpc.onConnect` when the argument is `true`. The next HTTP wire call of such a session answers 401 until it is authenticated again (see `rpc.onUnauthorized`).
- A handler registered while the connection is already open does not run for that connection. In a build without the WS endpoint the handlers never run and `isConnected()` is `false`.

## Concurrency

### Syntax

```ebnf
goStmt        ::= "go" ( exprStmt | block )
deferStmt     ::= "defer" ( exprStmt | block )
selectStmt    ::= "select" "{" selectCase* ( "default" "=>" ( stmt | block ) )? "}"
selectCase    ::= "case" ( target ( "," target )* "=" expr | expr ) "=>" ( stmt | block )
chanInit      ::= "chan" "<" type ">" "(" expr? ")"     (* no arg = unbuffered; arg must be int *)
```

| Operation | Type | Go | JS |
|---|---|---|---|
| `chan<T>(n)` | `chan<T>` | `make(chan T, n)` | `new __SovaChan(n)` |
| `ch.send(v)` | async, returns none | `ch <- v` | `await ch.send(v)` |
| `ch.recv()` | async, returns `(value: T, ok: bool)` | `v, ok := <-ch` | `await ch.recv()` |
| `ch.close()` | none | `close(ch)` | `ch.close()` |
| `len(ch)` | int | `len(ch)` | length |
| `go f(x)` / `go { ... }` | statement | goroutine | `Promise.resolve().then(async () => ...)` (a microtask, not parallel) |
| `defer call` / `defer { ... }` | statement | `defer` (LIFO) | per-function defer stack run in `finally` (LIFO) |
| `after(ms)` / `every(ms)` | built-in returning `chan<none>` | timer channel | `setTimeout` / `setInterval` channel |

Select case forms:
- `case x = ch.recv() =>` binds the value.
- `case x, ok = ch.recv() =>` binds value and ok.
- `case ch.send(v) =>` is a send case.
- `case ch.recv() =>` and `case _ = ch.recv() =>` receive and discard.
- `default =>` makes the select non-blocking.

On the frontend, `select` lowers to `await __sovaSelect([...], default)`.

```sova
package conc on backend

func main() {
    let ch = chan<int>(4)
    let sig = chan<bool>(1)
    go {
        ch.send(1)
        ch.send(2)
    }
    defer println("done")
    let v, ok = ch.recv()
    println(v)
    select {
        case x = ch.recv() => println(x)
        case sig.send(true) => println("sent")
        case _ = after(50).recv() => println("timeout")
        default => println("none")
    }
    println(len(sig))
    ch.close()
}
```

Rules and known defects:
- RULE: Channels can be typed by inference (`let ch = chan<int>(n)`) or annotated (`let c: chan<int>`, param `ch: chan<int>`).
- RULE: `for v in ch` receives values until the channel is closed and drained (Go `for v := range ch`, JS awaited `recv()` loop). The loop makes the enclosing function async.
- RULE: `go { ... }`, `go named(args)` and `go func() { ... }()` work on both sides.
- RULE: A select case body may be a single statement or a block `case x = ch.recv() => { ... }`.
- RULE: Channels and values used only in select cases (including a `send` case) count as used.
- NOTE: Go requires every non-`_` select binding to be used.
- `std/concurrent` provides `concurrent.after(ms, fn)` and `concurrent.every(ms, fn)`: callback timers that return a cancel func. Call them qualified. The unqualified `after(ms)` / `every(ms)` are the channel built-ins.
- `std/sync` provides `Mutex` (`lock`, `unlock`, `tryLock`), `RWMutex` (`rlock`, `runlock`, `lock`, `unlock`), `WaitGroup` (`add`, `done`, `wait`) and `Once` (`do(fn)`). Construct each with `new sync.Mutex()` and so on. They map to Go `sync`. On JS, `Mutex.lock`, `RWMutex.rlock`, `RWMutex.lock` and `WaitGroup.wait` are async externs: callers are awaited through async propagation, so they block the calling task until the lock is free or the counter reaches zero.
- No `async` / `await` keywords exist. Asynchrony propagates automatically from wire calls, channel ops and `async` externs (pass `propagate_async`).

## Deployment and Runtime

| Command | Behavior |
|---|---|
| `sova dev [file\|dir]` | Watch, recompile, and `go run` the backend with `SOVA_DEV=1`. One process serves wires and the frontend with live reload (SSE `/__sova/dev/sse`). Port: `[serve].port` (default 5173), falling back to the next free port unless `--strict-port`. Overrides: `--port`, `--host`. |
| `sova run` | Compile once and run in the foreground. Same port rules as dev, no watcher. The frontend is served like in dev, but without the live reload script: a page stays open across a backend restart. |
| `sova build [--dist dist] [--name N] [--target os/arch,...]` | Production binary `dist/<name>`. Name: `--name`, then `[build].output_name` (default `output`, so the default binary is `dist/output`). The frontend bundle and `index.html` are embedded with `go:embed`. NOTE: there is no `--prod` flag. |

- The backend binary runs the user `main()` FIRST, synchronously, and then boots the HTTP server. RULE: `main()` on the backend must return. Use `go { }` for background work.
- If the build has no wires, the binary only serves in dev (`SOVA_DEV=1`). Otherwise it exits after `main()`.
- Bind address:
  - Port: `WIRE_PORT` env, then `[wire].port`, then 8080.
  - Host: `WIRE_HOST` env, then `[wire].host`, then all interfaces.
  - `sova dev` / `sova run` inject `WIRE_PORT` and `WIRE_HOST` from the serve settings.
- Routes in the binary:
  - Wire patterns: `METHOD /path/{arg}` (Go 1.22 mux).
  - `/__sova/ws`: present when the session manager is on.
  - `/__sova/runtime.js` and `/__sova/<asset>`: immutable cache.
  - `/`: SPA fallback. Every other non-`/api/` path returns `index.html`.
- A custom shell can be supplied as `<web_dir>/index.html` (default `web/`).
- `sova.toml`:
  - `[wire] port, host, session_secret, session_grace_seconds`
  - `[serve] port, host, strict_port, frontend, web_dir`
  - `[build] output_name`
- Env vars:
  - `WIRE_PORT`, `WIRE_HOST`, `WIRE_SESSION_SECRET`, `WIRE_SESSION_GRACE`
  - `WIRE_BACKEND`: frontend base URL, read from `process.env` or `window.WIRE_BACKEND`. Defaults to same-origin.
  - `window.__sovaWSOverrideURL`: overrides the WS URL.
  - `SOVA_TEST_BYPASS_AUTH`
- NOTE: `WIRE_SESSION_COOKIE_SAMESITE` from the docs does not exist. The session cookie is always `SameSite=Lax`, so cross-origin deployments need a same-origin proxy.
- NOTE: WS `CheckOrigin` accepts every origin.

### Diagnostics quick reference (semantic category, `ERR.SEM.NNNN`)

| Code | Condition |
|---|---|
| 0012 | Async call (e.g. a wire call) in a top-level initializer or statement |
| 0013 | `wire` func on a shared side |
| 0014 | Non-transferable wired param or return type |
| 0015 | Duplicate METHOD + path |
| 0016 | `@` in a build with no wires |
| 0017 | `@` in a frontend file |
| 0018 | Wired var without a type annotation |
| 0019 | Unknown ruleset |
| 0020 | `@reactive` on any `const` |
| 0021 | Frontend wire called without a session handle |
| 0022 | Invalid transport value |
| 0023 | Transport not allowed for the side |
| 0024 / 0025 / 0026 | Raw wire: param count / param types / return value |
| 0027 | Conflicting param binding annotations |
| 0028 | `@path` param missing from `path` |
| 0034 | Import side mismatch |
| 0074 | Non-wired cross-side reference |
| 0075 | Unknown wire option name |
| 0076 | Wire option value of the wrong kind (non-literal, wrong literal type, bad `authz` form) |
| 0077 | Assignment to a `const` |
| 0078 | Unknown annotation name |
| 0079 | `synth` declared outside an `on synth` file |

## Annotations

### Syntax
```
annotation    := '@' ID ( '(' ( annotationArg ( ',' annotationArg )* )? ')' )?
annotationArg := ( softId ':' )? expr
```
Annotations go directly before these declarations (from the grammar): `let`/`const` (varDeclStmt, wired included), top-level `func`, function/method/ctor parameters (`funcParam`), `type` (also `type` inside an `extern { }` block), fields, `new` ctors, methods, `cast` decls, and field/method members of a `mixin`.
They are NOT allowed on: `interface`, `enum`, extern `func`/`let`, statements, or expressions.

RULE: `@name` and `@name()` mean the same thing.
RULE: Annotation names are case-sensitive. Lowercase names are compiler built-ins by convention. PascalCase names are synths by convention.
RULE: An annotation name must be a built-in (`reactive`, `structTag`, `cssClass`, `embed`, `asset`, `value`, `builtin`, `query`, `path`, `header`, `cookie`, `body`) or a synth registered by an `on synth` file in the build. Anything else is `ERR.SEM.0078`. Annotations emitted inside synth bodies are checked after expansion.
RULE: Synth expansion (`expand_synths`) runs before name resolution. Built-ins are read by later passes.

### Argument folding (`fold_annotations` pass)
Every annotation argument on a `func`, `let`/`const`, `type`, field, method or ctor is folded to a compile-time constant (`ir.AnnotationValue` of kind string | int | bool). Foldable forms:
- string / int / bool literal
- a reference to a `const` whose initializer can be folded
- `a + b` where both sides are strings (concatenation) or both are ints (addition)
- `( expr )`
- a template string `` `x${e}` `` whose parts all fold. int and bool parts are stringified.

Anything else gives `ERR.SEM.0029` "annotation '@X' argument must be a compile-time constant".
Wire binding annotations on parameters (`@query`, `@path`, `@header`, `@cookie`, `@body`) are folded and resolved the same way. Other parameter annotations are not folded.

### Built-in annotations

| Annotation | Valid targets | Args | Effect |
|---|---|---|---|
| `@reactive` | type field (any side); top-level `wire let` | none | Field: storage moves to `_name`. JS gets a tracking getter, a setter, `set<Name>(v)` and `observe<Name>(fn): func()`. Go gets `set<Name>`/`observe<Name>`. Every `obj.f = v` assignment goes through the setter. Wire let: the frontend gets a reactive cell, and backend writes push to clients. |
| `@structTag(k, v)` | field (accepted on other targets but has no effect there) | exactly 2 strings, `k` non-empty | Adds `k:"v"` to the Go struct tag. Multiple tags with the same `k` are joined with one space. Every field not prefixed with `__` gets `json:"<name>"` automatically unless you set your own `json` tag. A wrong shape gives `ERR.SEM.0040`. |
| `@embed(path)` | top-level `const` of type `string`, `[]byte`, `bytes` or `map<string, string>`; type field of the same types | 1 relative path string | Bakes the file contents in at compile time; a `map<string, string>` target bakes in a whole directory. See Embed. |
| `@asset(path, to:, quality:, maxWidth:, maxHeight:)` | top-level `const` of type `string` | path + optional named or positional options (positional order is to, quality, maxWidth, maxHeight) | Stages the file as a static asset and sets the const to its URL `"/__sova/<stem>-<sha256[:16]><ext>"`. Optional image transcoding. See Assets. |
| `@cssClass` | param, field | none | Metadata for the LSP only: marks the slot as a CSS class for completion, hover, go-to-definition, references, and unknown-class warnings. No codegen effect. Strix uses it on `HtmlElement.class`. |
| `@query(name?)` `@path(name?)` `@header(name?)` `@cookie(name?)` `@body` | parameter of a `wire func` (backend) | optional rename string | Chooses where the HTTP wire handler reads the parameter. Two different bindings on one param give a diagnostic. `@path` requires a `:name` placeholder in an overridden path. |
| `@value` | `type` inside an `extern` block | none | Go maps the extern type as a value (`pkg.T`) instead of a pointer (`*pkg.T`). |
| `@builtin` | func / type / let in `std` | none | Internal: the declaration is provided by the runtime, so no code is emitted. Do not use in user code. |

RULE: `@reactive` on any `const` (top-level, local or wired) gives `ERR.SEM.0020`.
NOTE: Test files (`.test.sova`) use the keywords `test`, `setup`, `teardown`, `assert` and `tag:`, not annotations. There are no test annotations.
NOTE: The docs list `@reactive`, `@structTag`, `@embed` and `@cssClass` only. `@asset`, the wire param bindings, `@value` and `@builtin` exist in the compiler but are undocumented.

### `@reactive` details
```sova
type Counter {
    @reactive n: int = 0
}

func demo() {
    let c = new Counter()
    let stop = c.observeN(func(old: int, nv: int) { println(nv) })
    c.n = 4
    c.setN(5)
    stop()
}
```
- RULE: Each `@reactive` field `x` reserves the method names `setX` and `observeX` (first letter upper-cased). A user method with one of those names gives `ERR.SEM.0072`.
- JS getter: calls `globalThis.__sovaReactiveRead(this, "x")` when it is set. That hook is how Strix tracks dependencies.
- JS setter: stores the value, then calls every observer as `(old, new)`. It does not compare old and new, so assigning the same value still notifies.
- `observeX(fn)` returns an unsubscribe `func()`.

### Assets (`@asset`) and the image pipeline
```sova
@asset("./logo.png", to: "webp", quality: 80, maxWidth: 512)
const LogoUrl: string = ""
```
- RULE: The target must be a `const` (`ERR.SEM.0064`) declared as `string` (`ERR.SEM.0065`). Path rules are the same as for `@embed`. The size cap is 32 MiB.
- `to:` is one of `png | jpeg | jpg | gif | webp`. `quality:` is 1..100. `maxWidth:`/`maxHeight:` are ints >= 0. Resizing keeps the aspect ratio, never upscales, and uses CatmullRom.
- A transform runs only if at least one option is set. If `to:` is missing, the format is taken from the source extension.
- An unknown option gives `ERR.SEM.0070`. A decode or encode failure gives `ERR.SEM.0071`.
- The generated backend serves `/__sova/<staged>`. Use the const as an `Img(src: LogoUrl)` value.

## Synth (Custom Annotations)

### Grammar
```
synthDecl     := 'synth' ID synthParams? 'on' synthSide? synthKind ID '{' synthItem* '}'
synthParams   := '(' funcParamList? ')'
synthSide     := 'frontend' | 'backend' | 'shared'
synthKind     := 'type' | 'field' | 'func' | 'method' | 'ctor' | 'param' | 'let'
synthItem     := 'emit' 'on' ID '{' annotation* '}'
               | 'emit' 'append' 'to' ID '{' expr '}'
               | 'emit' fieldDecl
               | 'emit' methodDecl
               | 'emit' ctorDecl
               | 'for' ID 'in' ID '.' ID ( 'where' '!'? ID '.' ID )? '{' synthItem* '}'
```
`where`, `to` and `append` are soft keywords. They stay usable as ordinary identifiers elsewhere.

### Where synths live
- RULE: A synth only registers if its file header says `on synth`, for example `package mylib/annotations on synth`. A `synth` in a frontend, backend or shared file gives `ERR.SEM.0079`, and uses of it give `ERR.SEM.0078`.
- RULE: `on synth` files are skipped by binding, name resolution, and both the Go and JS emitters.
- RULE: Synth names live in one global, build-wide namespace. Every `on synth` file of every package in the build, including dependencies, is registered. Declaring the same name twice gives `ERR.SEM.0048`.
- Convention: list the synth package under `[dependencies]` and import it with `import "pkg/annotations" using *`. The compiler resolves synths without the import, but the import keeps the code readable for tools.

### Targets (use sites)
| kind | attaches to | iterable members | string props | bool props |
|---|---|---|---|---|
| `type` | top-level `type` decl | `.fields` `.methods` `.ctors` | `name` | `isExtern` |
| `field` | field of a top-level type | none | `name`, `type` | `isShared`, `isPrivate` |
| `func` | top-level `func` | `.params` | `name` | `isAsync`, `isWired` |
| `method` | method of a type | `.params` | `name` | `isShared`, `isPrivate`, `isAsync` |
| `ctor` | `new(...)` of a type | `.params` | none | `isShared` |
| `param` | param of a top-level func, method or ctor | none | `name`, `type` | `isVariadic` |
| `let` | top-level `let`/`const` (wired included) | none | `name` | `isConst`, `isWired` |

- RULE: Using a synth on the wrong kind gives `ERR.SEM.0049`, and that use is dropped.
- `type` string property: for custom types it is the type name (`"User"` or `"pkg.User"`). For primitives it is `""`.
- An unknown bool property in `where` evaluates to false, with no diagnostic. An unknown string property is left as a normal field access.

### Side constraint
| synth declares | backend file | frontend file | shared file |
|---|---|---|---|
| (none) | yes | yes | yes |
| `backend` | yes | no | yes |
| `frontend` | no | yes | yes |
| `shared` | no | no | yes |

A violation gives `ERR.SEM.0055`.
NOTE: The docs give the code as `ERR.SEM.0017`. The compiler emits `ERR.SEM.0055`.

### Parameters and arguments
- RULE: Every param without a default needs an argument. Trailing params with defaults may be omitted, and their default is substituted (`synth Col(name: string, size: int = 10)` accepts `@Col("x")` and `@Col("x", 20)`). Too few or too many arguments give `ERR.SEM.0050`.
- Arguments may be positional, or named with `name: value`. Positional args bind until the first named one.
- Substitution: any `VarRef` whose name matches a param is replaced with a clone of the use-site argument expression. This happens in:
  - emitted annotation arguments
  - `emit append` fragments
  - defaults of emitted fields and params
  - bodies of emitted methods: `return`, `let`, expression statements, assignments, and `if`/`while` conditions and bodies
- `<bind>.name` and `<bind>.type`, where `<bind>` is the target bind or a loop variable, become string literals at expansion time.
- Emitted annotation arguments are then folded like hand-written ones, so they must end up constant.

NOTE: The docs say synth params are NOT substituted into emitted method bodies. In the compiler they are: `emit func label(): string { return prefix }` returns the argument. Emitted ctor bodies are not substituted.

### Body verbs
| verb | valid in | effect |
|---|---|---|
| `emit on B { @a ... }` | any | If `B` is the synth's own target bind, the annotations replace the `@Synth` use, in place. If `B` is a loop variable, the annotations are appended to that element's list. An unknown `B` gives `ERR.SEM.0052`. |
| `emit append to R { expr }` | any | Appends the substituted expr to the compiler cache entry `synth_reg:R` (`[]Expr`). Nothing in the standard pipeline reads it; it is a hook for generators. |
| `emit <fieldDecl>` | `on type` only | Clones a new field onto the target type. Field annotations and the default are substituted. |
| `emit <methodDecl>` | `on type` only | Clones a new method onto the target type. It resolves inside the user's package, so `this` and the user's imports are in scope. |
| `emit <ctorDecl>` | `on type` only | Adds one extra ctor per emit. |
| `for v in B.m [where [!]v.p] { ... }` | any | Iterates `B.m` (see the table above) and runs the inner body per element. An unknown member gives `ERR.SEM.0053`. |

Using `emit field`, `method` or `ctor` in a synth that is not `on type` gives `ERR.SEM.0054`.
RULE: Body items run in source order. Members emitted earlier are visible to a later `for f in T.fields` in the same synth.

### Expansion fixpoint
- Expansion runs in rounds. In each round, every synth annotation found on any site is expanded. The rounds repeat until nothing changes, up to 16 rounds.
- Emitted annotations may themselves be synths, so synths can chain.
- An annotation still unexpanded after 16 rounds (for example a self-emitting synth) gives `ERR.SEM.0051` and is dropped.

### Example
```sova
package app/anno on synth

synth Col(name: string, size: int) on backend field F {
    emit on F {
        @structTag("gorm", "column:" + name + `;size:${size}`)
    }
}

synth Tagged(prefix: string) on type T {
    emit on T {
        @structTag("t", prefix + T.name)
    }
    for f in T.fields where !f.isPrivate {
        emit on f {
            @structTag("json", prefix + f.name)
        }
    }
    emit func label(): string {
        return prefix
    }
}
```
```sova
package app/b on backend

import "app/anno" using *

@Tagged("x_")
type User {
    @Col(name: "mail", size: 99)
    email: string = ""
    private secret: string = ""
}
```
After expansion:
- `User` gets `@structTag("t","x_User")`.
- `email` gets `@structTag("gorm","column:mail;size:99") @structTag("json","x_email")`.
- `secret` is untouched.
- `User.label()` returns `"x_"`.

### Tooling
- `sova synth list` prints every registered synth with its signature, for example `Col(name: string, size: int) on backend field F`.
- `sova synth check` runs the pipeline through expansion and reports diagnostics.
- `sova synth expand [--file f] [--out dir]` re-emits the source after expansion and folding.
- LSP: `@` completion lists the built-ins plus every synth. Hover and go-to-definition work on `@Synth`.

## Embed

### Surface
```sova
@embed("./x.css")
const Css: string = ""

@embed("./font.woff2")
const Font: []byte = []

type Widget {
    @embed("./tpl.txt")
    template: string = ""
}

@embed("./migrations")
const Migrations: map<string, string> = {}
```
- Target: either a top-level `const` (`ERR.SEM.0056` for a `let`, or for a declaration with more than one target), or a type field. Fields have no `const` requirement.
- Type: `string` is read as UTF-8 text. `[]byte` or `bytes` is read as raw binary. `map<string, string>` embeds a directory (see Directory embeds). Any other type gives `ERR.SEM.0057`.
- The initializer is a required placeholder (`""`, `[]` or `{}`). It is discarded.
- Path: argument 0, a relative string after folding. It is resolved against the directory of the declaring source file, not the project root, and this also holds for dependency packages.
  - absolute or non-string path: `ERR.SEM.0058`
  - missing file or a directory: `ERR.SEM.0059`
  - resolves outside the project or source root: `ERR.SEM.0061`
- Size cap: 8 MiB per file (`ERR.SEM.0060`).

STATUS: planned. The error message mentions `[build.embed] max-bytes`, but the manifest has no such key yet.

### Lowering
| decl | backend (Go) | frontend (JS) |
|---|---|---|
| const string | `//go:embed __embeds/<hash>-<name>` + `var X string`. The file is copied to `<out>/__embeds/`. | `const X = "<content>";` |
| const []byte | `//go:embed` + `var X []byte` | `const X = Uint8Array.from(atob("<b64>"), c => c.charCodeAt(0));` |
| field | the default is replaced with an inlined literal (a string, or an array of int bytes) | same |

- An embed in a shared file produces both sides from the same content.
- `sova dev` watches embedded files and recompiles when they change.
- `sova test` stages embedded files too, so `@embed` constants work in test builds on both sides.

### Directory embeds
```sova
@embed("./migrations")
const Migrations: map<string, string> = {}
```
- RULE: A target of type `map<string, string>` must point at a directory. Every regular file below it is read as UTF-8 text, recursively. The key is the path relative to that directory with `/` separators (`"0001_init.sql"`, `"seed/0001_data.sql"`). Files are visited in lexical order; map iteration order is not guaranteed, so sort the keys when order matters.
- Works on a top-level `const` and on a type field, on every side. The content is inlined as a map literal on both backends; there is no `//go:embed` for directories.
- A directory path on a `string` or bytes target gives `ERR.SEM.0059` ("is a directory"). A file path on a map target gives `ERR.SEM.0059` ("is not a directory").
- The 8 MiB cap applies to the sum of all files in the directory (`ERR.SEM.0060`).
- SCSS preprocessing does not run for directory embeds.
- `sova dev` watches the files that existed at the last compile. A file added to the directory is picked up by the next recompile.

### SCSS (`internal/scss`)
- If the path ends in `.scss` or `.sass`, the compiled CSS is embedded instead of the raw file. The compiler shells out to `sass` or `dart-sass`, found on PATH.
- `sova.toml` settings:
  - `[build.scss] command = "/path/sass"` pins the binary.
  - `[build.scss] enabled = false` turns Sass off.
- No preprocessor available, or Sass disabled: `ERR.SEM.0062`. Sass compile error: `ERR.SEM.0063`.
- `sova dev` does not watch `@use` partials.

STATUS: planned. Watching partials is not implemented, and there is no in-process Sass compiler.

### CSS class tooling (`internal/cssclasses`)
- Used by the LSP only. It extracts class selectors from project `.css` and `.scss` files, including embedded and `@StyleFile` styles.
- These classes feed completion, hover, go-to-definition, references and unknown-class warnings at `@cssClass` slots, for example `Div(class: "...")`.
- Strings with several classes are checked one token at a time.
- Without `@cssClass`, the LSP falls back to suggesting class names in any string literal.

## Frontend and Composables

### Composable types
```sova
mixin Composable {
    children: []any = [ ]
}
```
`Composable` is declared in `std/__globals__`, so no import is needed.
- RULE: A type is composable if its `with` clause names `Composable`, either unqualified or as `__globals__.Composable`. The compiler then sets `IsComposable`.
- RULE: A composable type can be used before its declaration: in an earlier file of the package or above its `type` in the same file. `T(args)`, `T(args) { ... }` and the bare child `T { ... }` all resolve regardless of order.
- RULE: For a composable type `T`, you can write `T(args)` without `new`. Named args bind to the synthetic field ctor or a matching user ctor. A non-composable type still requires `new` (`Foo(a: 1)` gives "expected function").

### Composable call grammar
```
FuncCallExpr   := expr '(' funcArgList? ')' composableBody?
composableBody := '{' composableChild* '}'
composableChild := softId ( '.' softId )? '{' composableChild* '}'   (bare child)
                 | expr | ifStmt | forStmt | whileStmt | switchStmt
```
- RULE: A trailing `{ ... }` after a call is a composable body only if the callee resolves to a composable type. Otherwise the error is `ERR.TYP.0001` "expected composable type".
- RULE (`composableAllowed`): a composable body cannot follow a call that sits, through expressions only, inside the condition of `if`, `else if`, `while` or `for`. In that position `{` opens the statement block instead. Wrap the call in parentheses to allow it: `if (Div() { "x" }) == d { }`.
- RULE: The bare-child forms `Name { ... }` and bare `Name` (a class reference) are valid only directly inside a composable body. In any other expression position, `return Div { }` fails to parse. Write `return Div() { ... }` there.
- RULE: A composable with no children can be written `Hr()`, or as a bare `Hr` inside a body. A bare class reference is instantiated by the Strix mount layer.

RULE: Composables can be package-qualified: `dom.Div(...) { }`, `dom.Span(...)` and the bare child `dom.Span { }` work like their unqualified forms.

### Allowed children
| child | handling |
|---|---|
| a composable expression | pushed as is |
| an expression of a non-composable type T | If exactly one composable type in the build declares `cast(x: T)`, the compiler wraps the child in that cast. Otherwise the value is pushed raw. Strix mounts strings and numbers as text nodes. |
| a `func(): any { ... }` literal | pushed raw. Strix mounts it as reactive text that re-evaluates in an `effect`. |
| `if` / `for` / `while` / `switch` | Runs once while the tree is built. Inside these blocks (nested ones included), every expression statement pushes its value into the parent's `children`: calls `f(...)`, composable calls with bodies `P() { }`, bare children `P { }` and `dom.P { }`, and literals. Assignments and `let` statements run normally. |

- RULE: Bare children `P { }` are only valid inside a composable body or its `if`/`for`/`while`/`switch` blocks. Elsewhere they give `ERR.SYN.0005`. A function literal inside a child block starts a normal body again. Helper methods that return a subtree and `Show`/`For` still work:
```sova
func row(s: string): Composable {
    return Span() { s }
}
```
Then `for it in self.items { self.row(it) }`.
- RULE: Children are pushed in source order, expression and statement children interleaved: `Div { A  if c { f() }  B }` yields `[A, f(), B]`. Variables used only inside a child (`if` condition, loop, expression) count as used.
- NOTE: An `if` or `for` child is evaluated once and is not reactive. For reactive conditions or lists, use Strix `Show` or `For`.

### JS lowering
```js
((() => { const __c = Ctor(fields...);
  __c.children.push(<expr child>);
  if (cond) { __c.children.push(f()); };
  __c.children.push(<next expr child>);
  return __c; })())
```
- Children are emitted in source order.
- `Ctor` is the mangled ctor function, with defaults filled in for omitted args.
- The IIFE is an arrow function, so `this` inside the body refers to the enclosing method's receiver.
- Sova `func` literals also lower to arrow functions. Even so, `let self = this` before the tree is the idiom used in Strix code.

### Conversion idiom
- RULE: Convert to a string with `x as string`. `string(x)` is a syntax error, because `string` is a type keyword. The docs' `string(this.count)` is wrong.

## Strix

### Packages
| import path | contents |
|---|---|
| `strix` (core) | `effect`, `onDispose`, `computed`, `Computed<T>`, `batch`, `untracked`, `flushSync`, `mount`, `unmount`, `MountRecord`, `registerAdapter`, `Component`, lifecycle hooks, `Slot`, `findSlot`, `Style`, `StyleUnscoped`, `appCss`, `Binding`, `bind`, `StrixApp`, `createApp` |
| `strix/dom` | `HtmlElement` mixin; element composables; `Tag`, `NodeRef`, `mountElement`; `Show`, `For` |
| `strix/svg` | `SvgElement` mixin; SVG element composables (`Svg`, `G`, `Path`, `Use`, ...) |
| `strix/trail` | router: `Route`, `Trail`, `TrailView`, `Link`, `push`, `replace`, `back`, `forward`, `currentPath`, `currentParams`, `param` |
| `strix/nest` | stores: `Store` mixin, `useNest` |
| `strix/tongue` | i18n: `Tongue`, `t`, `setLocale`, `locale` |
| `strix/annotations` | synth pack (`on synth`): `@Reactive`, `@ReactiveShared`, `@Route`, `@PageTitle`, `@StyleFile` |

All Strix packages are `on frontend`.

NOTE: `Show` and `For` are in `strix/dom`, not core.

`sova.toml` dependencies (path form):
```
strix = { path = ".../core" }
"strix/dom" = { path = ".../dom" }
```

### Rendering model (v0.1)
- RULE: `mount` and `createApp().mount` call a component's `view()` exactly once. `view()` is NOT wrapped in an effect and is NOT re-run when state changes.
- Reactivity is fine-grained and comes only from these places:
  1. a function child, which becomes reactive text
  2. a function-valued element attribute, which becomes a reactive attribute
  3. `Show`
  4. `For`
  5. `TrailView`
  6. `bind(...)`
  7. an explicit `effect` or `computed`

NOTE: The docs claim the "framework re-runs view() when a reactive dependency changes". It does not. A static child such as `P { "Clicks: " + (this.count as string) }` never updates. Write `P { func(): any { return "Clicks: " + (self.count as string) } }` instead.

Mount dispatch (`__mountInto`), checked in this order:
1. string or number: a text node
2. Promise: mounted asynchronously when it resolves
3. a function without a prototype (closure): reactive text
4. a class reference: instantiated, then mounted
5. a node with `mountSelf(parent)`: its returned DOM node, then its `children` mounted into it, unless `__strixOwnsChildren` is true
6. a node with `view()`: a component
7. a node with a registered adapter (`registerAdapter(typeName, fn(node, parent): dom)`)
8. anything else: nothing is rendered

### Components
```sova
type Counter with Composable, Component {
    @reactive count: int = 0

    func view(): Composable {
        let self = this
        return Div(class: "page") {
            P { func(): any { return "Clicks: " + (self.count as string) } }
            Button(onClick: func() { self.count = self.count + 1 }) { "+1" }
        }
    }
}
```
- `mixin Component {}` is a marker. At runtime a component is detected by its `view()` method; `func view(): Composable` is the convention.
- A component's own `children` field holds what the user passed in its body. Read it with `this.children` or `findSlot`.
- Lifecycle hooks are free functions, called inside `view()` or inside code reached from it:
  - `onMount(fn)`: runs after the component's subtree is mounted.
  - `onUnmount(fn)`: runs when the component is unmounted: from `unmount(rec)`, when a `Show` around it hides, or when its `For` row is removed.
  - Mounting the same component instance again (a `Show` that hides and shows) calls `view()` again and starts with empty hook lists, so hooks registered by an earlier mount do not run twice.
  - `onBeforeUpdate(fn)` and `onUpdated(fn)`: accepted, but see the NOTE below.
  - Outside `view()` these calls do nothing.

NOTE: `onBeforeUpdate` and `onUpdated` callbacks are stored but never invoked by the runtime.
NOTE: The docs show lifecycle as methods (`func onMount() {}` on the type). Such methods are never called. Use `onMount(func() { ... })` inside `view()`.

### DOM elements (`strix/dom`)
`mixin HtmlElement { @cssClass class: any = ""; id: any = ""; style: any = ""; title: any = ""; attrs: any = none; ref: any = none }`

| element types | extra fields beyond HtmlElement |
|---|---|
| `Div Span P H1..H6 Section Nav Main Header Footer Article Aside Ul Ol Li Table Thead Tbody Tr Pre Code Em Strong I B Small Sup Sub Kbd Abbr Blockquote Figure Figcaption Dl Dt Dd Summary Legend Hr Br` | none |
| `Tag` | `tag` (the element name, default `"div"`): renders any element, including custom elements |
| `Details` | `open`, `onToggle` |
| `Dialog` | `open`, `onClose`, `onCancel` |
| `Fieldset` | `disabled` |
| `Button` | `onClick`, `disabled`, `kind` (maps to the `type` attribute, default `"button"`) |
| `A` | `href`, `target`, `onClick` |
| `Img` | `src`, `alt`, `width`, `height` |
| `Input` | `kind` (`type`, default `"text"`), `value`, `placeholder`, `disabled`, `readonly`, `bind`, `onInput`, `onChange`, `onKeydown`, `onKeyup`, `onFocus`, `onBlur` |
| `Textarea` | `value`, `placeholder`, `rows`, `cols`, `disabled`, `readonly`, `bind`, `onInput`, `onChange` |
| `Label` | `forAttr` (maps to `for`) |
| `Form` | `action`, `method`, `onSubmit` |
| `Select` | `value`, `disabled`, `bind`, `onChange` |
| `Option` | `value`, `selected` |
| `Td`, `Th` | `colspan`, `rowspan` |

All fields are typed `any`. Only the declared fields can be passed as named args, because ctor matching is strict. Every other attribute and event goes through `attrs`.

- `attrs` is a map from the attribute name AS WRITTEN IN HTML to its value: `Div(attrs: {"data-stat": "str.mod", "aria-label": "Strength", "role": "button"})`. The values follow the attribute rules below, so a function is a reactive attribute and `"onPointerdown": func() { ... }` is an event listener. Keys are not aliased (`"for"`, not `forAttr`).
- RULE: `false` removes an attribute. ARIA states that need the text `false` take the string: `"aria-pressed": func(): any { ... return "false" }`.
- `ref` receives the created DOM node right after it was appended to its parent and before its children are mounted. It is either a callback `func(node: any)` or a `NodeRef` (`type NodeRef { node: any = none; func isMounted(): bool }`), whose `node` is set. Read the node in `onMount` or later. This is the hook for code that needs the real node, for example a third-party editor.
- `func mountElement(node: any, parent: any, tagName: string, namespace: string, aliases: map<string, string>): any` is the public building block for element packs outside `strix/dom`: call it from `mountSelf`. `namespace` is `""` for HTML. `aliases` maps field names to attribute names.

Attribute rules (`__domMount`, applied to every own property except `children`, `attrs`, `ref`, `tag` and names starting with `_`, then to every entry of `attrs`):
- value `none`/null: skipped. `false` or `""`: the attribute is removed. `true`: the attribute is present with an empty value.
- `class` is written to `className`. A `style` value that is an object is applied property by property.
- A function value whose key matches `on[A-Z]...` becomes `addEventListener(lowercase(key[2:]), fn)`. For example `onClick` listens for `click`, and `onKeydown` for `keydown`.
- Any other function value becomes a reactive attribute: `effect(() => applyAttr(k, v()))`. Example: `disabled: func(): bool { return self.busy }`.
- `value` on `Input` and `Textarea` and `checked` on `Input` (through `attrs`) are written to the live DOM property (`el.value`, `el.checked`), not to the HTML attribute. A function value therefore replaces what the user typed whenever it re-runs, and `none`, `false` or `""` clear the field. `Select` still writes `value` as an attribute; use `bind` there.
- `bind: Binding` sets up two-way binding. An effect copies `get()` into `el.value` (`el.checked` when `kind: "checkbox"`), and the `input` (`change`) event calls `set(e.target.value | e.target.checked)`.

### Show / For
```sova
Show(cond: func(): bool { return self.loading }) {
    P { "Loading..." }
}
Ul {
    For(
        each: func(): any { return self.items },
        key: func(item: any): any { return (item as Todo).id },
        render: func(item: any): any {
            let todo = item as Todo
            return Li() { todo.text }
        }
    )
}
```
- `Show(cond)`: `cond` must be a function. An effect evaluates it and touches the body only when the result flips. While the result stays truthy the mounted nodes are kept, even if a value read by `cond` changes (`cond: func(): bool { return self.current != none }` keeps the subtree when `current` is replaced by another value). Hiding unmounts the children: their effects stop and their `onUnmount` hooks run. Showing again mounts the same child instances anew.
- Reads made while the children of a `Show` are mounted are not recorded as dependencies of the `Show`. Only `cond` decides.
- `For(each, render, key?)`: `each` returns an array. `key` defaults to identity. Rows are diffed by key: added and removed rows are mounted and unmounted, and kept rows are moved. A kept row is re-rendered if its item is not shallow-equal to the previous one.
- Both render into a `<span style="display:contents">` placeholder and keep the current style scope. Inside an SVG (any parent in the SVG namespace except `foreignObject`) the placeholder is a `<g>`.
- NOTE: The placeholder is a real element between the parent and the rendered rows. Child combinators and structural pseudo-classes written against the parent (`ul > li`, `:first-child`, `:nth-child`) do not see the rows as direct children. Layout is not affected (`display: contents`).

### SVG elements (`strix/svg`)
```sova
import "strix/svg" using *

Svg(class: "arms", viewBox: "0 0 100 120", attrs: {"aria-hidden": "true"}) {
    Defs() {
        ClipPath(id: "shield") { Path(d: shieldPath) }
    }
    G(clipPath: "url(#shield)") {
        Rect(width: "100", height: "120", fill: func(): any { return self.fieldColor })
    }
    Path(d: shieldPath, fill: "none", stroke: "currentColor", strokeWidth: "4")
}
```
- Every element is created with `createElementNS("http://www.w3.org/2000/svg", tag)` (`svg.Namespace`). HTML element composables do not work inside an SVG, and SVG composables do not work outside of one.
- `mixin SvgElement { @cssClass class, id, style, fill, fillOpacity, fillRule, stroke, strokeWidth, strokeLinecap, strokeLinejoin, strokeDasharray, strokeDashoffset, strokeOpacity, opacity, transform, clipPath, clipRule, mask, onClick, attrs, ref }`. All fields are `any` and follow the attribute rules of `strix/dom`, including reactive function values.
- Camel case fields listed in `svg.AttributeNames` are written hyphenated (`strokeWidth` to `stroke-width`, `clipPath` to `clip-path`, `textAnchor` to `text-anchor`, `stopColor` to `stop-color`). All other fields keep their name (`viewBox`, `preserveAspectRatio`, `gradientUnits`). Anything else goes through `attrs` by its written name.

| element types | extra fields beyond SvgElement |
|---|---|
| `Svg` | `viewBox`, `width`, `height`, `preserveAspectRatio`, `role` |
| `G Defs Title Desc` | none |
| `Symbol` | `viewBox`, `preserveAspectRatio` |
| `Use` | `href`, `x`, `y`, `width`, `height` |
| `Path` | `d`, `pathLength` |
| `Circle` | `cx`, `cy`, `r` |
| `Ellipse` | `cx`, `cy`, `rx`, `ry` |
| `Rect` | `x`, `y`, `width`, `height`, `rx`, `ry` |
| `Line` | `x1`, `y1`, `x2`, `y2` |
| `Polygon`, `Polyline` | `points` |
| `Text` | `x`, `y`, `dx`, `dy`, `textAnchor`, `dominantBaseline` |
| `Tspan` | `x`, `y`, `dx`, `dy` |
| `Image` | `href`, `x`, `y`, `width`, `height`, `preserveAspectRatio` |
| `ClipPath` | `clipPathUnits` |
| `Mask` | `x`, `y`, `width`, `height`, `maskUnits` |
| `LinearGradient` | `x1`, `y1`, `x2`, `y2`, `gradientUnits`, `gradientTransform` |
| `RadialGradient` | `cx`, `cy`, `r`, `fx`, `fy`, `gradientUnits`, `gradientTransform` |
| `Stop` | `offset`, `stopColor`, `stopOpacity` |
| `Pattern` | `x`, `y`, `width`, `height`, `patternUnits`, `patternTransform`, `viewBox` |
| `ForeignObject` | `x`, `y`, `width`, `height` |

- `Show` and `For` from `strix/dom` work inside an SVG (see the placeholder rule above).
- The element names of `strix/svg` and `strix/dom` do not overlap, so both can be imported with `using *` in one file.

### Slots
```sova
type Card with Composable, Component {
    func view(): Composable {
        let header = findSlot(this, "header")
        return Div(class: "card") { header }
    }
}
```
Usage: `Card() { Slot(name: "header") { H1 { "Title" } } }`.
`Slot` produces no DOM of its own: `mountSelf` returns the parent. `findSlot(comp, name)` returns the matching child `Slot`, or `none`.

### Reactivity runtime (`strix` core)
| API | signature | semantics |
|---|---|---|
| `effect` | `(fn: func()): func()` | Runs `fn` now and records every `@reactive` read. Re-runs on a microtask when any of them changes; dependencies are re-collected on each run. Returns a stop function. An effect created while a node is being mounted is owned by that node (see below). |
| `onDispose` | `(fn: func())` | Registers `fn` to run when the node being mounted right now is unmounted. Does nothing outside of a mount. |
| `computed<T>` | `(fn: func(): T): Computed<T>` | Result is in `.value`, which is `@reactive`. `.stop()` disposes it. |
| `batch` | `(fn: func())` | Defers scheduled effects until the outermost `batch` returns, then flushes synchronously. Re-entrant. |
| `untracked<T>` | `(fn: func(): T): T` | Reads inside `fn` are not recorded. An effect created inside `fn` still records its own reads. |
| `flushSync` | `()` | Runs pending effects now. |

- Multiple writes within one task flush once, on a microtask.
- An effect that writes a field it reads loops forever. Do not write state inside `view()`.
- RULE (ownership): every effect created during `mountSelf`, inside an adapter or inside a component's `view()` belongs to the mount record of that node. This covers reactive attributes, reactive text, `Show`, `For`, `bind` and explicit `effect` or `computed` calls in `view()`. Unmounting the node stops them, so a removed subtree no longer reacts to state changes. An element pack that mounts children itself (a type with `__strixOwnsChildren`) keeps the records returned by `__mountInto` and releases them in an `onDispose` callback.
- An effect created outside of a mount (in `main`, in an event handler) has no owner. Stop it with the function `effect` returns.
- A `@reactive wire let` read on the frontend is tracked the same way. Without `@reactive`, every read is an async fetch and does not subscribe.

NOTE: The docs mention `runtime.flush()`. The real API is `flushSync()`.

### Styles
| construct | behavior |
|---|---|
| `with Style` + `func style(): string` | Injected once per type, at first mount. Every selector part gets `[data-s-<CtorName>-<hash>]` appended. Every element created inside that component's view (including inside `Show` and `For`) gets the attribute. `:global(sel)` escapes scoping. Rules go into `<style data-strix-scoped>`. |
| `with StyleUnscoped` + `style()` | Injected without changes into `<style data-strix-global>`. |
| `appCss(raw)` | Global CSS, de-duplicated by exact string. Usually called from a plugin. |
| `@StyleFile("./X.css" or ".scss")` on the TYPE | Expands to `@embed(path) private __strixStyleSource: string` plus `func style(): string`. The type still needs `with Style` or `with StyleUnscoped`. |

- RULE: The compiler does not check that `style()` exists. A type with `Style` but no `style()` gets no CSS.

NOTE: The docs place `@StyleFile` on `func view()`. That gives `ERR.SEM.0049`, because the synth is `on frontend type T`. Put it on the type declaration.

### App and plugins
```sova
func main() {
    createApp(func(): any { return new TodoList() })
        .use(func(app: any) { Trail(routes) })
        .use(func(app: any) { appCss(":root { --brand: #14b8a6; }") })
        .mount(browser.doc().body().handle())
}
```
- `createApp(viewFn: any): StrixApp`. `viewFn` is either a factory function or a root instance.
- `.use(plugin): StrixApp` accepts either `func(app: any)` or an object with `install(app)`.
- `.mount(target): MountRecord` runs the plugins in registration order, then builds the root, then mounts it.
  - A second `.mount` call returns an empty record.
  - `target` is a DOM node, for example `browser.doc().body().handle()` from `std/browser`.
- `mount(node, target): MountRecord` is the plain alternative. `unmount(rec)` runs `onUnmount` callbacks, stops effects, and removes the DOM.

### Router (`strix/trail`)
```sova
let routes = [
    new Route(path: "/", view: func(p: any): any { return new Home() }),
    new Route(path: "/users/:id", view: func(p: any): any { return new UserDetail() }),
    new Route(path: "*", view: func(p: any): any { return new NotFound() }),
]
```
- `Route { path: string; view: any }`. `view(params)` returns a composable.
- Matching:
  - A `:name` segment captures that segment into params.
  - `*` or `/*` matches any path.
  - Otherwise the path must have the same number of segments as the pattern.
  - Routes are tried in order and the first match wins.
- `Trail(routes)` installs the router: it sets the routes, adds a `popstate` listener once, and syncs from `location.pathname`. Use history mode.
- `TrailView()` is the outlet. It re-mounts the matched view whenever `currentPath` changes.
- `Link(target: "/x", class:, id:) { ... }` renders an `<a href>`. A plain left click calls `push`. Modifier clicks keep the browser default.
- Navigation: `push(path)`, `replace(path)`, `back()`, `forward()`.
- Reading state: `currentPath(): string` and `currentParams(): any` are reactive reads. `param(name): string` returns `""` when the param is missing.

NOTE: The docs write `Link(to: ...)`. The real field is `target`.
NOTE: The docs also show `new Route { path = ... }`. That syntax is invalid; use `new Route(path: ..., view: ...)`.

### Stores (`strix/nest`)
- `mixin Store {}` is documentation only.
- `useNest(proto: any): any` returns a singleton per class. The first instance passed in wins; later calls discard their argument.
- Cast the result: `let s = useNest(new CounterStore()) as CounterStore`.
- A top-level `let store = new S()` in a frontend package is an equivalent singleton.

### i18n (`strix/tongue`)
- `Tongue(locale, fallback, messages)`. `messages` has the shape `{ "en": { "key": "Hi {name}", "nav": { "home": "Home" } } }`.
- `t(key, params): string`. `params` is required; pass `none` when there are none.
  - Dot keys walk nested objects.
  - `{name}` placeholders are interpolated from `params`.
  - Lookup falls back to the fallback locale, then to the key itself.
- `t` reads the reactive locale, so it only updates when used inside a reactive context, for example `P { func(): any { return t("k", none) } }`.
- `setLocale(loc)` changes the locale. `locale(): string` reads it.

### `strix/annotations` (synth pack, every entry `on frontend`)
| synth | target | expands to |
|---|---|---|
| `@Reactive` | type | `@reactive` on every field |
| `@ReactiveShared` | type | `@reactive` on each `shared` field |
| `@Route(path)` | func | `@structTag("strix.route", path)` plus `emit append to strixRoutes { path }`. Metadata only: the router does not consume it, so you still call `Trail([...])` yourself. |
| `@PageTitle(title)` | type | `@structTag("strix.title", title)`. Metadata only. |
| `@StyleFile(path)` | type | an embedded private `__strixStyleSource` field plus a `style()` method |

`@Reactive` and `@ReactiveShared` are frontend-only synths. They work on frontend and shared types. On a backend file they give `ERR.SEM.0055`.

## Interop (extern)

`extern` binds host-language code (Go on backend, JavaScript on frontend) to Sova-typed declarations. The compiler type-checks the Sova signature and pastes the mapping string into the emitted code verbatim; it does NOT check the host code. Errors in mapping strings surface only at `go build` / esbuild / runtime.

### Grammar

```ebnf
externDecl        = "extern" ["default"] [STRING] "{" { externItem } "}" ;
externItem        = externFunc | externVar | typeDeclStmt | interfaceDeclStmt ;
externFunc        = ["async"] "func" id [genericParams] "(" [funcParamList] ")" [":" type] "=" externMapping ;
externVar         = ("let" | "const") id ":" type "=" externMapping ;
externMapping     = STRING                                             (* simple mapping *)
                  | "{" externSideMapping { "," externSideMapping } "}" ;  (* per-side mapping *)
externSideMapping = ("frontend" | "backend") [ "(" STRING ")" ] ":" STRING ;
```

- `extern` is a top-level statement only. Commas between side mappings are optional in practice (stdlib uses both newline-separated and comma-separated forms).
- Module STRING (block level or per-side) may carry a version: `"path@version"`. Split at the LAST `@`; a leading `@` (npm scope, `"@scope/pkg"`) is not treated as a version separator.
- `extern let/const` requires an explicit type annotation.
- Inside `extern`, `type`/`interface` declarations are bodyless contracts (methods are signatures only; synthetic constructors are dropped).
- NOTE: Forms shown in older docs (`extern type X { frontend: "Date" }`, top-level `extern let X = {...}` outside a block, `func f() = {...}` outside `extern {}`) are NOT valid grammar.

### Examples

```sova
package app on frontend
extern "lodash" {
    func chunk<T>(a: []T, n: int): [][]T = "@mod.chunk"
    const VERSION: string = "@mod.VERSION"
}
extern default "dayjs" {
    func dayjs(s: string): any = "@mod"
}
extern {
    async func sleepMs(ms: int) = "(ms) => new Promise(r => setTimeout(r, ms))"
    func log(v: any) = "console.log"
    let innerWidth: int = "window.innerWidth"
}
```

```sova
package app on backend
extern "github.com/minio/minio-go/v7@v7.0.66" {
    func newClient(host: string): any = "func(h string) any { c, _ := minio.New(h, &minio.Options{}); return c }"
}
extern "golang.org/x/crypto@v0.31.0" {
    func hash(p: string): string = {
        backend("golang.org/x/crypto/argon2"): "func(p string) string { ... argon2.IDKey(...) ... }"
    }
}
```

```sova
package util on shared
extern {
    func upper(s: string): string = {
        frontend: "(s) => String(s).toUpperCase()",
        backend("strings"): "strings.ToUpper"
    }
}
```

### Side rules

| File side | Allowed mapping | Extern types/interfaces | Emitted for |
| --- | --- | --- | --- |
| `on frontend` | simple STRING (JS) or per-side `{frontend: ...}` | allowed (frontend-only) | JS only |
| `on backend` | simple STRING (Go) or per-side `{backend: ...}` | allowed (backend-only) | Go only |
| `on shared` | per-side mapping only | ERROR | both; each side picks its branch |

- RULE: In a shared file a simple STRING mapping is an error: `ERR.SEM.0007 extern 'x' in a shared file must use a shared mapping with both 'frontend' and 'backend' branches`.
- RULE: Extern `type`/`interface` in a shared file is an error (`ERR.SEM.0030`). Put native type bindings in a frontend or backend file.
- RULE: Referencing a side-specific extern type from a file of the other side is an error ("extern type 'X' is backend-only and cannot be referenced from a frontend file").
- RULE: In a shared file a per-side mapping must supply both branches. A mapping that omits `frontend` or `backend` is the same error: `ERR.SEM.0007 extern 'x' in a shared file must use a shared mapping with both 'frontend' and 'backend' branches`.
- RULE: Extern funcs obey normal side visibility: a frontend-only extern is callable only from frontend code, etc. Importing a backend package from a frontend or shared file is `ERR.SEM.0034`.

### Mapping string semantics

| Mapping shape | Go emission (function) | JS emission (function) |
| --- | --- | --- |
| Dotted identifier `a.b.c` | `a.b.c(args...)`; if first segment equals the last path segment of the module, it is qualified with that import | `a.b.c(args...)` |
| Any other expression (func literal, arrow fn) | `(expr)(args...)` | `(expr)(args...)` |

- Every extern func compiles to a wrapper `func <mangled>(params) ret { return <mapping>(params...) }` (Go) / `function <mangled>(__p0, __p1, ...) { return <mapping>(__p0, ...) }` (JS). Arguments are passed positionally, in declaration order.
- Extern let/const compile to a module-level variable initialized once from the mapping expression (Go: `var x T = <expr>`; JS: `let`/`const x = <expr>`). NOTE: docs claim the value is inlined at each use site; it is not.
- RULE: The mapping must evaluate to a callable whose host signature matches the Sova signature after type mapping (see table below). Go is strict: `strconv.ParseInt` cannot be bound directly to `(s: string, base: int, bits: int)` because Sova `int` is `int64` and Go wants `int`. Use a Go func literal adapter.
- `@mod` placeholder:
  - JS: every `@mod` is replaced by the generated import binding (`__sova_mod_<name>`) of the module that applies to the mapping: the per-side module of a `frontend("<module>")` branch if present, else the block module of `extern "<module>"`. This holds for simple mappings and for the `frontend` branch of per-side mappings.
  - JS: in a `frontend("<module>")` branch, a dotted mapping whose first segment equals the module's last path segment (scope `@` stripped) is qualified with the import binding: `frontend("lodash"): "lodash.chunk"` emits `__sova_mod_lodash.chunk`.
  - Go: `@mod` is replaced by the full module path (works only for single-segment stdlib paths like `strconv`). Prefer writing the package name directly (`minio.New`, `strings.ToUpper`).
- Testing: in `sova test` mode every extern (except in `std/testing`) gets a mock hook keyed by its original Sova name; `testing.mock("name", value)` overrides it.
- JS: unreachable extern funcs are pruned; Go emits all. Calls inside field default initializers of reachable types (`handle: any = newHandle()`) count as reachable.

### Module resolution

Backend (Go):

| Source | Effect |
| --- | --- |
| `backend("path")` per-side module | Adds `import "path"` (alias inferred from mapping body, else last path segment). Takes precedence over the block module for the import. |
| `extern "path" { ... }` block module | Used as the import when the side mapping has no module of its own. |
| `"path@vX.Y.Z"` on either | Adds `require <path> <version>` to generated `go.mod`, then `go mod tidy` runs. |
| Go stdlib packages used in a body but not declared | Added by `goimports` post-processing (gorm port relies on this for `reflect`). Reliable for stdlib only. |

- Version forms accepted: `vX.Y.Z[-pre]`, `latest`, or a >=7-char hex commit. Others: `ERR` "invalid version pin".
- RULE: All pins for one module path must agree across the build, else `ERR` "pinned to conflicting versions". An unpinned occurrence inherits the pin from elsewhere.
- `go mod tidy` runs whenever the generated Go imports a third-party module (first path segment contains a dot), a pin exists, or the session manager is needed. Unpinned modules resolve to their latest version; pin (`@version`) for reproducible builds.
- Multi-package Go module pattern: pin the MODULE on the block (`extern "golang.org/x/crypto@v0.31.0"`), import the SUBPACKAGE per side (`backend("golang.org/x/crypto/argon2")`). Pinning a subpackage path produces a malformed `require`.
- `go.sum` is persisted to `<project>/.sova/go.sum` and restored on later builds.
- Frontend-file extern modules do not contribute Go pins.

Frontend (JS):

| Source | Effect |
| --- | --- |
| `extern "module" { ... }` | `import * as __sova_mod_<name> from "module";` at top of `output.js` |
| `extern default "module" { ... }` | `import __sova_mod_<name> from "module";` (ESM default import) |
| `frontend("module")` per-side module | `import * as __sova_mod_<name> from "module";` (namespace import; shares the binding with any block import of the same module) |

- One import per module path per build; the first `extern` block seen decides default vs namespace import.
- Bare module specifiers are resolved by esbuild against `.sova/npm/node_modules` in `sova build`, `sova dev` and `sova run` when the project has npm dependencies (see npm section). A version suffix on a JS module string is stripped and ignored; npm versions come from `sova.toml`.
- Globals (`console.log`, `window.x`, `Math.floor`) need no module.

### Type mapping

| Sova | Go | JS |
| --- | --- | --- |
| `int` | `int64` | `number` |
| `float` | `float64` | `number` |
| `bool` | `bool` | `boolean` |
| `string` | `string` | `string` |
| `char` | `rune` | string (1 char) |
| `byte` | `byte` | `number` |
| `[]T` | `[]T'` | `Array` (`[]byte` is an Array of numbers, not `Uint8Array`) |
| `[N]T` | `[N]T'` | `Array` |
| `map<K, V>` | `map[K']V'` | plain object `{}` |
| `option<T>` | `*T'` (`nil` = none) | value or `null`/`undefined` |
| `(A, B)` tuple | `[]any{a, b}` | Array `[a, b]` |
| `func(A): R` | `func(A') R'` | function |
| `any` | `any` | any value |
| `error` | `*sovaError` (struct, field `Message string`) | `Error` object |
| `option<error>` | `**sovaError` | `Error` or `null` |
| generic `T` (type param) | `any` | any value |
| numeric enum | named Go int type | number |
| payload enum | `*<Enum>` | object |
| Sova `type` | `*<mangled struct>` (fields exported, names mangled) | class instance |
| extern `type X` in `extern "m"` | `*m.X` (or `m.X` with `@value` annotation on the type) | host object |
| extern `interface X` in `extern "m"` | `m.X` | (no emission) |
| `chan<T>` | `chan T'` | Sova channel runtime object |

- RULE: Go multi-return `(T, error)` cannot be bound directly. Adapter pattern:
  ```sova
  extern {
      func parseInt(s: string): (int, option<error>) = {
          backend("strconv"): "func(s string) []any { v, err := strconv.ParseInt(s, 10, 64); if err != nil { e := &sovaError{Message: err.Error()}; return []any{int64(0), &e} }; return []any{v, (**sovaError)(nil)} }"
      }
  }
  ```
  Tuple elements are type-asserted on destructure, so slots must hold exactly the mapped Go type (typed nils, `int64` not `int`).
- RULE: Backend mappings may call generic Go functions (`slices.Contains`, `slices.Index`). The Go emitter adds the mapping's imports directly; it never emits `var _ = pkg.Sym` keep-alives.
- RULE: Prefer `option<T>` returns (`*T`, return `nil` for none) over tuples for fallible host calls. Stdlib convention: no panics, return `option<T>`, `""`, `false`, or an empty slice on failure.
- RULE: Treat host handles as `any` and downcast inside the mapping (`db.(*gorm.DB)`); this is how stdlib and ported libraries bind Go objects.
- RULE: Do not pass Sova `type` instances into hand-written Go expecting concrete struct names (mangled names are not stable). Pass `any` and use reflection, or pass primitives.

### Extern types and interfaces

```sova
package app on backend
extern "strings" {
    type Builder {
        func WriteString(s: string): (int, error)
        func String(): string
    }
    func newBuilder(): Builder = "func() *strings.Builder { return &strings.Builder{} }"
}
```

- Field and method names are emitted VERBATIM (no capitalization, no mangling): Go members must be written with their exported Go name (`String`, `Name`).
- Methods are called directly on the host value (`b.String()`). Same mapping rules apply: Go methods returning multiple values do not fit Sova tuple shape (assignment mismatch); wrap them in extern funcs instead.
- Block module is required on the backend so the type is qualified (`*strings.Builder`).
- `with ExternType` on a Sova type: backend emits Go struct embedding; frontend emits `class X extends Host`.
- Frontend `new ExternType(args)` emits `new <Host>(args)`: the bare type name for a module-less `extern { }` block (`new Date("2020-01-01")`), or `new __sova_mod_<name>.<Type>(args)` for a type declared in `extern "<module>"`. `with ExternType` uses the same host name in `class X extends <Host>`.
- RECOMMENDED: Most stdlib/ported code avoids extern types entirely and stores host objects in `raw: any` / `handle: any` fields of a regular Sova type.

### Async

- `async func` in an extern marks the binding as returning a Promise on the JS side. Call sites are emitted with `await`, and the async-ness propagates up the caller chain automatically (`pass_propagate_async`); Sova source never writes `await`.
- RULE: Declare `async func` whenever the JS mapping returns a Promise; otherwise the caller receives the raw Promise.
- Go side ignores `async`: the Go mapping is an ordinary synchronous function. Shared `async` externs therefore read identically on both sides (e.g. `std/crypto`, `std/jwt`, `std/fetch`).
- Frontend `main` becomes `async` when it (transitively) calls async code.

### Struct tags

- `@structTag("ns", "value")` on a field of a Sova type emits a Go struct tag; repeated entries for the same namespace are joined with a space. Default field tag is `json:"<name>,omitempty"`; override with `@structTag("json", "...")`. Used by GORM and any Go reflection-based library.

### extern vs wire

- `extern`: same-tier host call (Go from backend, JS from frontend).
- `wire`: cross-tier call (frontend invoking a backend Sova function). Never use extern to reach the other tier.

## npm and Bundling

### sova.toml dependency tables

```toml
[dependencies]                 # Sova packages (may themselves carry npm/Go deps)
gorm  = { git = "https://github.com/sova-lang/ported-libraries", subdir = "gorm/core", tag = "gorm-v0.1.0" }
dayjs = { path = "../dayjs-sova" }

[npm-dependencies]             # JS packages
dayjs    = "^1.11"                                            # bare semver range
stripeJs = { package = "@stripe/stripe-js", version = "^2.0" } # alias != npm name
chalk    = { version = "^5.0", default = true }               # force default import
editor   = { package = "@scope/editor", version = "^3.0", bindings = false } # install only, bindings are handwritten
```

| `[npm-dependencies]` field | Meaning | Default |
| --- | --- | --- |
| `version` | npm semver range | `"latest"` |
| `package` | real npm name when it differs from the alias key | alias key |
| `default` | `true`: generate `extern default "<pkg>"`; `false`: namespace import | auto-detected from `.d.ts` (`export =` / `export default`) |
| `bindings` | `false`: install the package but generate no Sova bindings; the project binds it with its own `extern "<pkg>"` declarations | `true` |

DependencySpec fields for `[dependencies]`: `version`, `git`, `tag`, `branch`, `rev`, `path`, `subdir`, `workspace`. Also `[dev-dependencies]`, `[overrides]`, `[workspace] members/default-members/dependencies`.

Go module dependencies are NOT declared in `sova.toml`; they come from `@version` pins in extern module strings (see Interop).

### npm pipeline (`sova build`, `sova dev`, `sova run`)

1. Collect `[npm-dependencies]` from the project (DIRECT) and, recursively, from every Sova dependency's `sova.toml` (TRANSITIVE).
2. Cache key = sha256 of the merged table, stored in `.sova/npm/.cache-key`. If unchanged and bindings present: skip.
3. Write synthetic `.sova/npm/package.json`, run `npm install` in `.sova/npm/`; install `@types/<pkg>` fallbacks for packages without own `.d.ts`.
4. DIRECT deps only, and only those without `bindings = false`: run `ts2sova-generator` to translate `.d.ts` into Sova bindings under `.sova/npm/bindings/<alias>/` (requires `SOVA_TS2SOVA_BUNDLE=/path/bundle.js` (node) or `SOVA_TS2SOVA_DEV_REPO=/path/repo` (bun)). TRANSITIVE deps are install-only; their Sova bindings must be committed in the library package.
5. Generated binding sources are compiled together with the project (`package <alias>`; `import "<alias>"`).
6. esbuild bundles `output.js` with `NodePaths = [.sova/npm/node_modules]`, resolving the bare imports emitted by `extern "<pkg>"`. `sova build` writes a minified, hashed bundle into `assets/`. `sova dev` and `sova run` bundle `output.js` in place (unminified, linked source map chained to the Sova sources) after every compile; this step is skipped when the project has no npm dependencies.

- RULE: Recommended workflow: a library author generates bindings once, commits them in a Sova package with `[npm-dependencies]`; consumers add that package under `[dependencies]` and need only `node`/`npm`.
- RULE: `bindings = false` is the way to bind a package by hand, for example when its `.d.ts` is too large or uses shapes ts2sova cannot translate. The package is installed and bundled like any other, no `import "<alias>"` package exists for it, and every use goes through `extern "<pkg>" { ... }` blocks in the project. Changing the key changes the cache key; bindings generated earlier for that alias are removed.
- `sova test` runs steps 1-5 as well. When the project has npm dependencies, the emitted test `output.js` is bundled in place into one classic script (esbuild, IIFE format, same `NodePaths`) before the JS runner (goja or `--browser`) loads it, so tests may call code that imports npm packages. With `--browser` the packages load eagerly, as in the built app. For goja each generated `import` becomes a proxy that loads its package on first use, so a package that needs a DOM or an engine feature goja lacks fails only the tests that touch it and the other JS tests keep running. Test such code with `--browser`.
- `sova dev` and `sova run` run steps 1-6 once at startup (install and bindings use the same cache key), compile the generated binding sources with the project on every recompile, and serve the bundled `output.js`.

Cache layout:

```
.sova/npm/
  .cache-key  package.json  package-lock.json  node_modules/
  bindings/<alias>/sova.toml  bindings/<alias>/<alias>.sova (or several files)
```

### ts2sova generated shape

| TS construct | Sova output |
| --- | --- |
| interface / class | Sova `type` wrapper with `handle: any`, typed getters/setters, typed methods |
| class static method | top-level func `<TypeName><MethodName>` |
| function (overloads) | top-level `func` (one per overload; overload resolution picks) |
| enum | Sova `enum` (string payload if all members are string literals) |
| type alias | `using` when it resolves to a non-`any` type |
| top-level var | getter `func name(): T` |
| generics | retained (`func map<T, U>(arr: []T, fn: func(x: T): U): []U`) |
| conditional / mapped types | `any` |
| JSDoc | `///` doc comments |

Large libraries are split into one `.sova` file per source `.d.ts`, all declaring `package <alias>`. CommonJS-only libs without types (and no `@types/*`) cannot be bound.

### Bundler (esbuild, `sova build`)

| Option | Value |
| --- | --- |
| Entry | `<outputDir>/output.js` (a stub if no frontend code) |
| Format / Platform / Target | ESM / browser / ES2022 |
| Minify | whitespace + identifiers + syntax: on |
| KeepNames | on |
| TreeShaking | on |
| Sourcemap | linked, sourcesContent included (chained to Sova source) |
| Names | entry `runtime.[hash].js`, chunks `chunk.[hash].js`, assets `asset.[hash].<ext>` |
| File loaders | png jpg jpeg gif webp avif ico bmp svg woff woff2 ttf otf eot mp3 mp4 webm mov pdf |
| LegalComments | linked |

Output (`.output/` by default; binaries in `dist/`):

```
.output/assets/runtime.<hash>.js(.map)  manifest.json  index.html  chunk.<hash>.js  asset.<hash>.<ext>
.output/__embeds/  output.go  prod_helpers.go  go.mod
```

- `manifest.json`: `{"entry": "runtime.<hash>.js", "entry.map": "runtime.<hash>.js.map"}`.
- HTML shell: `web/index.html` (override via `[serve] web-dir`) is copied into `assets/` with the `<script src="/__sova/runtime.js">` tag rewritten to the hashed file; injected before `</body>` if missing; a default shell is used when absent.
- Go binary embeds `assets/` via `//go:embed assets`. Routes: `/__sova/runtime.js`, `/__sova/runtime.js.map`, `/__sova/<file>` (passthrough), `/` fallback to shell. Assets served with `Cache-Control: public, max-age=31536000, immutable`.
- `sova build` flags: `--dist` (default `dist`), `--name`, `--target os/arch[,os/arch]`, `--strip` (default true), `--with-debug-info`.
- STATUS: planned - `[build.bundler]` overrides in `sova.toml`; CSS extraction to separate `styles.[hash].css`.
- SCSS: `@embed`/`@StyleFile` of `.scss`/`.sass` shells out to external `sass` (dart-sass) on PATH or `[build.scss] command = "..."`; `[build.scss] enabled = false` forbids SCSS embeds. Compiled CSS is inlined as a string literal into the JS bundle.

### Env baking (related build step)

```toml
[env]
autoload = true
files = [".env", ".env.${profile}", ".env.local", ".env.${profile}.local"]
public_prefix = "PUBLIC_"
```

- Files read in order, later wins, missing files skipped; `${profile}` = `SOVA_PROFILE` (default `development`).
- Backend: `init()` calls `os.Setenv(k, v)` only for keys not already set at runtime.
- Frontend: `globalThis.__SOVA_ENV = {...}` at top of bundle, ONLY keys starting with `public_prefix` (default `""` exposes nothing).

## Standard Library

- Import: `import "std/<name>"`; qualifier = last path segment (`import "std/oauth2/presets"` -> `presets.discord`). `import "std/strings" using *` or `using { upper, lower }` brings names unqualified.
- No `sova.toml` entry needed; std ships with the compiler (`$SOVA_HOME`).
- Side: shared packages are usable everywhere; `on backend` packages are importable only from backend files; `on frontend` only from frontend files (`ERR.SEM.0034` otherwise; a shared file may import only shared packages).
- Names starting with a single `_` are package-private. Names starting with `__` are technically public but internal; do not use.
- Async column: `FE-async` means the call is async on the frontend (await inserted automatically, callers become async); always sync on the backend.
- No-panic policy: fallible APIs return `option<T>`, `""`, `false`, `0`, or an empty slice.

### Module index

| Import | Side | Content |
| --- | --- | --- |
| (none) `std/__globals__` | shared | `print`, `println`, `len`, `Composable` |
| `std/base64` | shared | base64 std + URL-safe |
| `std/browser` | frontend | DOM, storage, cookies, location, clipboard, dialogs |
| `std/concurrent` | shared | timers `after`, `every` |
| `std/crypto` | shared | hashes, HMAC, RSA, Ed25519, AES-GCM |
| `std/env` | shared | environment variables |
| `std/errors` | shared | `error` helpers |
| `std/fetch` | shared | outbound HTTP client |
| `std/fs` | backend | filesystem |
| `std/hex` | shared | hex encoding |
| `std/http` | backend | inbound HTTP (raw wires), typed wire responses |
| `std/iter` | shared | `Iterable<T>` protocol |
| `std/json` | shared | JSON encode/decode |
| `std/jwt` | shared | HS256 JWT |
| `std/list` | shared | `List`, `LinkedList`, concurrent variants |
| `std/maps` | shared | map presence check, delete, sorted keys |
| `std/math` | shared | math functions, constants |
| `std/oauth2` | backend | OAuth 2.0 auth-code + PKCE client |
| `std/oauth2/presets` | backend | Discord/Google/GitHub/Microsoft providers |
| `std/oidc` | backend | OIDC id_token verification |
| `std/password` | backend | Argon2id, bcrypt |
| `std/path` | shared | `/`-separated path manipulation |
| `std/random` | shared | PRNG, CSPRNG bytes, seeded `Rng`, `WeightedPool` |
| `std/rpc` | frontend | wire-call interceptors |
| `std/s3` | backend | S3-compatible object storage (minio-go) |
| `std/streams` | shared | LINQ-style `Stream<T>` |
| `std/strings` | shared | string helpers |
| `std/sync` | shared | `Mutex`, `RWMutex`, `WaitGroup`, `Once` |
| `std/testing` | shared | test harness helpers, mocks |
| `std/time` | shared | `Instant`, `Duration`, `Zone`, `Date`, `DateTime` |
| `std/uuid` | shared | UUID v4 and v7 |
| `std/zip` | backend | in-memory ZIP |

### Globals (no import) - `std/__globals__`, shared

| Signature | Purpose |
| --- | --- |
| `func print(msg: any)` | write to stdout / console, no newline |
| `func println(msg: any)` | write with newline |
| `func len(x: any): int` | length of string (UTF-8 bytes), array, slice, map, channel |
| `mixin Composable { children: []any = [] }` | UI tree node mixin (`type X with Composable`) |

### std/base64 - shared

| Signature | Purpose |
| --- | --- |
| `func encode(data: string): string` | standard base64 (RFC 4648, `+/`, `=` padding) |
| `func decode(data: string): string` | decode standard; `""` on malformed input |
| `func encodeURL(data: string): string` | URL-safe (`-_`), no padding |
| `func decodeURL(data: string): string` | decode URL-safe |

### std/hex - shared

| Signature | Purpose |
| --- | --- |
| `func encode(data: string): string` | lower-case hex of UTF-8 bytes |
| `func decode(data: string): string` | hex to string; odd-length input yields `""` |

### std/uuid - shared

| Signature | Purpose |
| --- | --- |
| `func v4(): string` | random v4 UUID (secure RNG) |
| `func v7(): string` | time-ordered v7 UUID: 48-bit Unix millisecond timestamp plus random bits (secure RNG). Sorts by creation time and matches PostgreSQL 18 `uuidv7()`. No monotonic counter within one millisecond. |
| `func isValid(s: string): bool` | canonical UUID check: version digit 1 to 8 and RFC 9562 variant (`8`, `9`, `a`, `b`). Same rule on both sides; the nil UUID is rejected. |
| `func version(s: string): int` | version digit 1 to 8, or `0` when `s` is not a valid UUID |

### std/json - shared

| Signature | Purpose |
| --- | --- |
| `func encode(value: any): string` | compact JSON; `""` on unencodable value |
| `func encodePretty(value: any): string` | JSON indented 2 spaces |
| `func decode(s: string): any` | parse; `none` on malformed input; result supports `v["key"]` indexing |
| `func decodeInto(s: string, target: any): bool` | typed parse: fills `target` (an instance the caller created, e.g. `new Sheet()`) from a JSON object. Members missing from the JSON keep their current value, unknown members are ignored. Nested Sova types, slices, maps and options come back as their declared types with methods on both sides. `false` on malformed input or when `s` is not an object. |
| `func isValid(s: string): bool` | syntax check |

NOTE: stdlib overview doc says `parse`/`stringify`; actual names are `encode`/`decode`.

### std/jwt - shared

| Signature | Async | Purpose |
| --- | --- | --- |
| `func signHS256(payloadJson: string, secret: string): string` | FE-async | sign, returns `header.payload.signature` |
| `func verifyHS256(token: string, secret: string): bool` | FE-async | verify HS256 signature |
| `func decode(token: string): string` | FE-async | payload JSON without verification |

### std/maps - shared

Maps are passed as `any`, so every `map<K, V>` is accepted without a copy.

| Signature | Purpose |
| --- | --- |
| `func has(m: any, key: any): bool` | true if `m` holds an entry for `key`, also when the stored value is a zero value |
| `func remove(m: any, key: any): bool` | deletes the entry in place; true if an entry was deleted |
| `func sortedKeys(m: any): []string` | keys of a `map<string, V>` sorted by Unicode code point order, identical on both sides; `[]` for anything else |

RULE: `for k, v in m` visits entries in an unspecified order that differs between the sides (Go randomizes, JS uses insertion order). Shared code whose result depends on the order must loop over `maps.sortedKeys(m)` instead.

### std/strings - shared

| Signature | Purpose |
| --- | --- |
| `func contains(s: string, needle: string): bool` | substring test (empty needle -> true) |
| `func startsWith(s: string, prefix: string): bool` | prefix test |
| `func endsWith(s: string, suffix: string): bool` | suffix test |
| `func upper(s: string): string` | upper-case |
| `func lower(s: string): string` | lower-case |
| `func trim(s: string): string` | strip leading/trailing whitespace |
| `func replace(s: string, old: string, repl: string): string` | replace all |
| `func split(s: string, sep: string): []string` | split (empty sep -> single chars) |
| `func join(parts: []string, sep: string): string` | join |
| `func compare(a: string, b: string): int` | `-1`, `0` or `1` by Unicode code point order, identical on both sides. The way to sort strings: `streams.of(xs).sortedBy(func(a: string, b: string): bool { return strings.compare(a, b) < 0 })` |

### std/errors - shared

| Signature | Purpose |
| --- | --- |
| `func wrap(err: error, msg: string): error` | new error `"msg: <err>"` (just `msg` if err is none) |
| `func message(err: option<error>): string` | message or `""` |
| `func isNone(err: option<error>): bool` | `err == none` |

### std/concurrent - shared

| Signature | Purpose |
| --- | --- |
| `func after(ms: int, fn: func()): func()` | run once after delay; returns cancel func (Go `time.AfterFunc` / JS `setTimeout`) |
| `func every(ms: int, fn: func()): func()` | run repeatedly; returns stop func (Go ticker goroutine / JS `setInterval`) |

### std/env - shared

Backend reads the process environment; frontend reads `globalThis.__SOVA_ENV` (see Env baking).

| Signature | Purpose |
| --- | --- |
| `func get(name: string): string` | value, `""` when unset or empty |
| `func getOr(name: string, fallback: string): string` | value, `fallback` when unset or empty |
| `func has(name: string): bool` | set (even if empty) |
| `func lookup(name: string): option<string>` | `none` when unset, value (possibly `""`) otherwise |

Idiom: `let port = env.lookup("PORT") ?? "3000"`.

### std/path - shared

Pure `/`-separator semantics on both sides.

| Signature | Purpose |
| --- | --- |
| `func join(parts: []string): string` | join with `/`, normalize `.`/`..`, collapse slashes |
| `func clean(p: string): string` | normalize |
| `func dirname(p: string): string` | everything before last `/` |
| `func basename(p: string): string` | last component |
| `func ext(p: string): string` | extension incl. dot (`".json"`) |
| `func isAbsolute(p: string): bool` | starts with `/` |
| `func stem(p: string): string` | basename without extension |
| `func withExt(p: string, newExt: string): string` | replace extension |

### std/math - shared

| Signature | Purpose |
| --- | --- |
| `func abs(x: float): float` / `func absInt(x: int): int` | absolute value |
| `func sign(x: float): float` | -1, 0, 1 |
| `func floor(x: float): float`, `ceil`, `round`, `trunc` (same shape) | rounding (`round`: ties away from zero) |
| `func sqrt(x: float): float`, `cbrt` | roots |
| `func pow(base: float, exp: float): float` | power |
| `func log(x: float): float`, `log2`, `log10`, `exp` | logarithms / e^x |
| `func sin(x: float): float`, `cos`, `tan`, `asin`, `acos`, `atan`, `sinh`, `cosh`, `tanh` | trig (radians) |
| `func atan2(y: float, x: float): float` | quadrant-aware arctangent |
| `func min(a: float, b: float): float`, `max` | float min/max |
| `func minInt(a: int, b: int): int`, `maxInt` | int min/max |
| `func isNaN(x: float): bool`, `isInf` | float classification |
| `const PI: float`, `E`, `TAU`, `INFINITY` | constants |

### std/random - shared

| Signature | Purpose |
| --- | --- |
| `func nextInt(): int` | non-negative PRNG int |
| `func nextFloat(): float` | [0, 1) |
| `func intBetween(lo: int, hi: int): int` | [lo, hi) |
| `func floatBetween(lo: float, hi: float): float` | [lo, hi) |
| `func nextBool(): bool` | random bool |
| `func bytes(count: int): []byte` | CSPRNG bytes |
| `func hex(byteCount: int): string` | CSPRNG bytes hex-encoded (2*n chars) |
| `func seeded(seed: int): Rng` | deterministic generator |
| `type Rng` - `new()`, `new(seed: int)` | seeded PRNG with mutable state |
| `Rng.nextInt(): int` | next value in [1, 2147483647) |
| `Rng.nextFloat(): float`, `Rng.intBetween(lo: int, hi: int): int`, `Rng.floatBetween(lo: float, hi: float): float`, `Rng.nextBool(): bool` | as module funcs, from this sequence |
| `type WeightedPool<T>` - `new()` | weighted random selection |
| `WeightedPool.add(item: T, weight: float)` | add item |
| `WeightedPool.size(): int`, `isEmpty(): bool`, `totalWeight(): float` | inspection |
| `WeightedPool.pick(remove: bool = false): option<T>` | weighted pick (`none` if empty); optionally remove |
| `WeightedPool.pickWith(rng: Rng, remove: bool = false): option<T>` | pick using given `Rng` |

### std/crypto - shared

All hex outputs are lower-case. RSA keys are PEM strings; Ed25519 keys are base64 PKCS#8 (private) / SPKI (public).

| Signature | Async | Purpose |
| --- | --- | --- |
| `func sha256(data: string): string` | FE-async | hex digest (64 chars) |
| `func sha512(data: string): string` | FE-async | hex digest (128 chars) |
| `func sha1(data: string): string` | FE-async | hex digest (legacy) |
| `func hmacSha256(key: string, data: string): string` | FE-async | hex HMAC |
| `func hmacSha512(key: string, data: string): string` | FE-async | hex HMAC |
| `func randomBytes(n: int): string` | FE-async | n CSPRNG bytes as hex |
| `type RsaKeyPair { privateKey: string, publicKey: string }` | - | PEM pair |
| `type Ed25519KeyPair { privateKey: string, publicKey: string }` | - | base64 pair |
| `func rsaGenerate(bits: int): RsaKeyPair` | FE-async | new RSA key pair (>= 2048 recommended) |
| `func rsaEncrypt(publicKey: string, plaintext: []byte): []byte` | FE-async | RSA-OAEP SHA-256 |
| `func rsaDecrypt(privateKey: string, ciphertext: []byte): []byte` | FE-async | inverse; empty slice on failure |
| `func rsaSign(privateKey: string, data: []byte): []byte` | FE-async | RSA-PSS SHA-256 |
| `func rsaVerify(publicKey: string, data: []byte, signature: []byte): bool` | FE-async | verify RSA-PSS |
| `func ed25519Generate(): Ed25519KeyPair` | FE-async | new Ed25519 pair |
| `func ed25519Sign(privateKey: string, data: []byte): []byte` | FE-async | sign |
| `func ed25519Verify(publicKey: string, data: []byte, signature: []byte): bool` | FE-async | verify |
| `func aesEncrypt(key: []byte, plaintext: []byte): []byte` | FE-async | AES-GCM (16/24/32-byte key); output `nonce(12) + ciphertext + tag(16)`; empty on bad key |
| `func aesDecrypt(key: []byte, blob: []byte): []byte` | FE-async | inverse; empty slice on failure |

### std/fetch - shared (outbound HTTP)

Backend uses Go `net/http`; frontend uses browser `fetch`. Transport errors never throw: `Response.status == 0` and `body` holds the error text.

| Signature | Async | Purpose |
| --- | --- | --- |
| `type Response { status: int, body: string, bodyBytes: []byte, headers: map<string, string> }` | - | response (`bodyBytes` filled on backend only; one value per header) |
| `Response.ok(): bool` | - | 2xx |
| `type Request { method: string = "GET", url: string, body: string, headers: map<string, string>, timeoutMs: int = 30000 }` | - | builder |
| `func request(method: string, url: string): Request` | - | new builder |
| `Request.header(name: string, value: string): Request` | - | set header (chainable) |
| `Request.bearer(token: string): Request` | - | `Authorization: Bearer` |
| `Request.withBody(body: string, contentType: string): Request` | - | raw body |
| `Request.withJson(value: any): Request` | - | JSON body + content type |
| `Request.timeout(ms: int): Request` | - | per-request timeout |
| `Request.send(): Response` | FE-async | execute |
| `func get(url: string): Response` | FE-async | one-shot GET |
| `func post(url: string, body: string, contentType: string): Response` | FE-async | one-shot POST |
| `func postForm(url: string, body: string): Response` | FE-async | POST `application/x-www-form-urlencoded` (body pre-encoded) |
| `func postJson(url: string, value: any): Response` | FE-async | POST JSON |
| `func urlEncode(value: string): string` | - | RFC 3986 form encoding of one value |

```sova
let r = fetch.request("POST", "https://api.example.com/x").bearer(tok).withJson(payload).timeout(5000).send()
if r.status == 0 { /* transport error: r.body */ } else if !r.ok() { /* 4xx/5xx */ }
```

### std/time - shared

Two layers: typed (preferred) and legacy raw ints. `Instant` wire-serializes as int64 nanos, `DateTime` as `(nanos, zoneName)`, `Date` as three ints.

Module functions:

| Signature | Purpose |
| --- | --- |
| `func instant(): Instant` | now |
| `func fromUnix(seconds: int): Instant`, `fromUnixMillis(ms: int)`, `fromUnixNanos(ns: int)` | construct Instant |
| `func parse(iso: string): option<Instant>` | RFC 3339 |
| `func seconds(n: int): Duration`, `millis`, `nanos`, `minutes`, `hours`, `days` | construct Duration (`days` = n*24h) |
| `func between(a: Instant, b: Instant): Duration` | b - a |
| `func utc(): Zone` | UTC |
| `func localZone(): Zone` | host local zone |
| `func zone(name: string): option<Zone>` | IANA zone lookup |
| `func today(): Date` | current date in UTC |
| `func todayIn(z: Zone): Date` | current date in zone |
| `func dateOf(year: int, month: int, day: int): Date` | construct Date |
| `func parseDate(iso: string): option<Date>` | `yyyy-MM-dd` |
| `func dateTimeOf(year: int, month: int, day: int, hour: int, minute: int, second: int, nano: int, zoneName: string): option<DateTime>` | construct DateTime |
| `func parseDateTime(iso: string): option<DateTime>` | RFC 3339 with offset |
| `func parseDateExact(input: string, pattern: string): option<Date>` | pattern parse |
| `func parseDateTimeExact(input: string, pattern: string, z: Zone): option<DateTime>` | pattern parse in zone |
| `func now(): int` | legacy: Unix seconds |
| `func unixMillis(): int` | legacy: Unix ms |
| `func unixNano(): int` | legacy: Unix ns |

`type Instant { nanos: int }`:

| Method | Purpose |
| --- | --- |
| `unix(): int`, `unixMillis(): int`, `unixNanos(): int` | epoch values |
| `toISO(): string` | RFC 3339 UTC (ns precision BE, ms FE) |
| `plus(d: Duration): Instant`, `minus(d: Duration): Instant` | shift |
| `diff(other: Instant): Duration` | this - other |
| `isBefore(other: Instant): bool`, `isAfter`, `equals` | compare |
| `inZone(z: Zone): DateTime` | wall clock in zone |
| `date(z: Zone): Date` | calendar date in zone |

`type Duration { nanos: int }`:

| Method | Purpose |
| --- | --- |
| `asSeconds(): float`, `asMillis(): int`, `asNanos(): int` | conversions |
| `inSeconds(): int`, `inMinutes(): int`, `inHours(): int` | whole units |
| `plus(other: Duration): Duration`, `minus(other: Duration): Duration` | arithmetic |
| `isZero(): bool`, `isNegative(): bool` | predicates |

`type Zone { name: string = "UTC" }`:

| Method | Purpose |
| --- | --- |
| `equals(other: Zone): bool` | same name |
| `offsetAt(i: Instant): Duration` | UTC offset at instant |
| `isDSTAt(i: Instant): bool` | DST in effect |
| `observesDST(year: int): bool` | zone has DST rules that year |

`type Date { year: int, month: int, day: int }`:

| Method | Purpose |
| --- | --- |
| `toISO(): string` | `yyyy-MM-dd` |
| `weekday(): int` | 0 = Sunday .. 6 |
| `plusDays(n: int): Date`, `plusMonths(n: int): Date`, `plusYears(n: int): Date` | shift |
| `daysUntil(other: Date): int` | whole days to other |
| `equals(other: Date): bool`, `isBefore`, `isAfter` | compare |
| `atStartOfDay(z: Zone): Instant` | 00:00 in zone |
| `format(pattern: string): string` | pattern format |

`type DateTime { nanos: int, zoneName: string }`:

| Method | Purpose |
| --- | --- |
| `instant(): Instant`, `zone(): Zone`, `date(): Date` | components |
| `year()`, `month()` (1-12), `day()`, `hour()`, `minute()`, `second()`, `nano()`, `weekday()` (all `: int`) | fields in own zone |
| `offset(): Duration`, `isDST(): bool` | zone info |
| `toISO(): string` | RFC 3339 with offset |
| `plus(d: Duration): DateTime`, `minus(d: Duration): DateTime` | shift |
| `withZone(z: Zone): DateTime` | same instant, other zone |
| `equals(other: DateTime): bool` (instant AND zone), `isBefore`, `isAfter` (instant only) | compare |
| `format(pattern: string): string` | pattern format in own zone |

Pattern tokens: `yyyy` `yy` `MM` `M` `dd` `d` `HH` `H` `mm` `m` `ss` `s` `SSS`; everything else is literal. Parsing is strict (no extra whitespace/trailing chars). STATUS: planned - locale month/weekday names.

### std/list - shared

`type List<T>` - `new()`, `new(initial: []T)`; backed by a native slice; iterable (`for x in list`).

| Method | Purpose |
| --- | --- |
| `size(): int`, `isEmpty(): bool` | size |
| `add(item: T)` | append |
| `get(idx: int): option<T>` | bounds-checked read |
| `set(idx: int, item: T)` | replace |
| `removeAt(idx: int): option<T>` | remove and return |
| `first(): option<T>`, `last(): option<T>` | ends |
| `clear()` | empty |
| `toSlice(): []T` | copy |
| `forEach(fn: func(T))` | iterate |
| `iter(): ListIterator<T>` | independent iterator |
| `next(): option<T>` | Iterable protocol (resets at end) |
| `stream(): streams.Stream<T>` | to Stream |

- `type ListIterator<T>` - `new(items: []T)`, `next(): option<T>`.
- `type ConcurrentList<T>` - lock-protected; same API as `List<T>` except no `stream()`; `iter()` iterates a snapshot.
- `type LinkedList<T>` - `new()`, `new(initial: []T)`; doubly linked. Methods: `size`, `isEmpty`, `addFirst(item: T)`, `addLast(item: T)`, `add(item: T)` (= addLast), `removeFirst(): option<T>`, `removeLast(): option<T>`, `first`, `last`, `get(idx: int): option<T>` (O(n)), `clear`, `toSlice`, `forEach`, `iter(): LinkedListIterator<T>`, `next`.
- `type LinkedNode<T>` - `new(value: T)`; `type LinkedListIterator<T>` - `new(start: option<LinkedNode<T>>)`, `next()`.
- `type ConcurrentLinkedList<T>` - lock-protected `LinkedList<T>`; `iter(): ListIterator<T>` over a snapshot.

### std/streams - shared

Eager, in-memory pipeline over slices. `type Stream<T>` - `new()`, `new(items: []T)`.

| Signature | Purpose |
| --- | --- |
| `func of<T>(items: []T): Stream<T>` | from slice |
| `func empty<T>(): Stream<T>` | empty |
| `func concat<T>(a: Stream<T>, b: Stream<T>): Stream<T>` | append streams |
| `filter(pred: func(v: T): bool): Stream<T>` | keep matches |
| `mapTo<U>(fn: func(v: T): U): Stream<U>` | map |
| `flatMapTo<U>(fn: func(v: T): []U): Stream<U>` | flat map |
| `take(n: int)`, `skip(n: int)` : `Stream<T>` | slice |
| `takeWhile(pred)`, `skipWhile(pred)` : `Stream<T>` | conditional slice |
| `peek(fn: func(v: T)): Stream<T>` | side effect, passthrough |
| `distinctBy<K>(keyFn: func(v: T): K): Stream<T>` | dedupe by key |
| `reverse(): Stream<T>` | reverse |
| `sortedBy(less: func(a: T, b: T): bool): Stream<T>` | stable insertion sort, O(n^2) |
| `count(): int`, `isEmpty(): bool` | size |
| `first(): option<T>`, `last(): option<T>` | ends |
| `firstOrElse(def: T): T`, `lastOrElse(def: T): T` | ends with default |
| `firstMatch(pred): option<T>` | first match |
| `allMatch(pred): bool`, `anyMatch(pred): bool`, `noneMatch(pred): bool` | predicates |
| `reduce<R>(seed: R, combine: func(acc: R, v: T): R): R`, `fold<R>` (alias) | fold |
| `forEach(fn: func(v: T))` | iterate |
| `toSlice(): []T`, `toList(): list.List<T>` | collect |
| `joinToString(sep: string, render: func(v: T): string): string` | join |
| `groupBy<K>(keyFn: func(v: T): K): map<K, []T>` | bucket |

### std/sync - shared

Backend wraps Go `sync`; frontend uses Promise-based shims. The blocking members (`Mutex.lock`, `RWMutex.rlock`, `RWMutex.lock`, `WaitGroup.wait`) are async on JS and are awaited automatically.

| Signature | Purpose |
| --- | --- |
| `type Mutex` - `new()`; `lock()`, `unlock()`, `tryLock(): bool` | mutual exclusion |
| `type RWMutex` - `new()`; `rlock()`, `runlock()`, `lock()`, `unlock()` | reader/writer lock |
| `type WaitGroup` - `new()`; `add(n: int)`, `done()`, `wait()` | completion barrier |
| `type Once` - `new()`; `do(fn: any)` | run at most once |

### std/iter - shared

| Signature | Purpose |
| --- | --- |
| `interface Iterable<T> { func next(): option<T> }` | `for x in v` protocol; structural (any type with `next(): option<T>` is iterable); `none` ends the loop |

### std/testing - shared

For `.test.sova` files run by `sova test`.

| Signature | Purpose |
| --- | --- |
| `func expectEqual(actual: any, expected: any): bool` | JSON-equal |
| `func expectContains(haystack: any, needle: any): bool` | string/slice contains |
| `func expectThrows(fn: func()): bool` | fn threw/panicked |
| `func expectSnapshot(name: string, value: any): bool` | snapshot compare |
| `func expectCompileError(src: string): bool` | src fails to compile |
| `func expectCompileOutput(src: string, marker: string): bool` | emitted output contains marker |
| `func failNow(message: string)` | abort test |
| `func mock(name: string, returnValue: any)` | mock extern/func by Sova name |
| `func mockVoid(name: string)` | void mock |
| `func mockCall(name: string, arg: any): any` | invoke mock |
| `func mockCallCount(name: string): int` | call count |
| `func mockLastArgs(name: string): []any` | last args |
| `func mockReset()` | clear mocks |
| `func mockTime(unixSecs: int)` / `func advanceTime(seconds: float)` / `func useRealTime()` | mocked clock |
| `func mockRandom(seed: int)` / `func random(): int` / `func useRealRandom()` | mocked RNG |
| `func awaitWires()` | wait for pending wire calls |
| `func disconnect()` | drop session WebSocket (integration harness) |
| `func currentSessionId(): string` | session id of active test request |
| `func signSessionId(id: string): string` / `func verifySessionId(token: string): bool` / `func sessionExists(id: string): bool` | session helpers |

### std/browser - frontend

| Signature | Async | Purpose |
| --- | --- | --- |
| `func localGet(key: string): string`, `localSet(key: string, value: string)`, `localRemove(key: string)`, `localClear()` | - | localStorage |
| `func sessionGet(key: string): string`, `sessionSet`, `sessionRemove`, `sessionClear` | - | sessionStorage |
| `func cookieGet(name: string): string`, `cookieSet(name: string, value: string, days: int)`, `cookieDelete(name: string)` | - | cookies |
| `func url(): string`, `pathname(): string` | - | location |
| `func goTo(target: string)`, `reload()` | - | navigation |
| `func queryParam(key: string): string`, `setQueryParam(key: string, value: string)` | - | query string |
| `func viewportWidth(): int`, `viewportHeight(): int`, `scrollTo(x: int, y: int)`, `scrollY(): int` | - | viewport |
| `func fetchText(url: string): string` | async | GET text |
| `func fetchJson(url: string): any` | async | GET JSON |
| `func fetchStatus(url: string): int` | async | GET status |
| `func postJson(url: string, body: string): string` | async | POST JSON string, returns text |
| `func copy(text: string)`, `func paste(): string` | async | clipboard |
| `func confirm(msg: string): bool`, `alert(msg: string)`, `prompt(msg: string, fallback: string): string` | - | dialogs |
| `func consoleLog(v: any)`, `consoleWarn`, `consoleError` | - | console |
| `func doc(): Document` | - | global document |
| `func query(selector: string): Element`, `byId(id: string): Element`, `create(tagName: string): Element` | - | element lookup/creation |
| `type Document` - `new()`; `query`, `byId`, `create`, `body(): Element`, `head(): Element`, `title(): string`, `setTitle(t: string)` | - | document |
| `type Element` - `new(handle: any)`; `handle(): any`, `exists(): bool` | - | DOM wrapper (missing element -> `exists() == false`) |
| `Element.text()/setText(t)`, `html()/setHtml(h)`, `value()/setValue(v)`, `checked()/setChecked(c: bool)` | - | content |
| `Element.addClass(c)`, `removeClass(c)`, `toggleClass(c)`, `hasClass(c): bool` | - | classes |
| `Element.attr(name): string`, `setAttr(name, v)`, `removeAttr(name)` | - | attributes |
| `Element.appendChild(child: Element)`, `remove()`, `clear()`, `dispatch(event: string)` | - | tree/events |
| `Element.listen(event: string, handler: func(any)): func()`, `onClick`, `onChange`, `onInput`, `onSubmit` (handler only) | - | event listeners; return unsubscribe |

### std/rpc - frontend

Interceptors for the wire client runtime. `type WireContext { raw: any }`.

| Signature | Purpose |
| --- | --- |
| `func onBeforeCall(handler: func(WireContext)): func()` | hook before every wire request; returns unregister |
| `func onUnauthorized(handler: func(WireContext): bool): func()` | on HTTP 401; return true to retry |
| `func onServerVar(name: string, callback: func(any))` | server-pushed updates of `@reactive wire let` vars |
| `func onConnect(handler: func(bool)): func()` | WS connection opened; argument is true on a reconnect |
| `func onDisconnect(handler: func()): func()` | open WS connection closed |
| `func isConnected(): bool` | WS connection is open right now |
| `func fnName(ctx: WireContext): string` | original Sova function name |
| `func method(ctx: WireContext): string` | HTTP verb |
| `func url(ctx: WireContext): string` | request URL |
| `func setHeader(ctx: WireContext, name: string, value: string)`, `getHeader(ctx, name): string`, `removeHeader(ctx, name)` | headers |
| `func abort(ctx: WireContext)` | short-circuit request |

### std/fs - backend

| Signature | Purpose |
| --- | --- |
| `type Stat { exists: bool, isDir: bool, isFile: bool, size: int, modTime: int }` | stat result |
| `func stat(p: string): Stat` | single-call stat |
| `func exists(p: string): bool`, `isFile(p)`, `isDir(p)` | predicates |
| `func size(p: string): int`, `modTime(p: string): int` (Unix s) | metadata |
| `func readString(p: string): option<string>` | read text; `none` on failure |
| `func readBytes(p: string): []byte` | read bytes; `[]` on failure |
| `func writeString(p: string, contents: string): bool`, `writeBytes(p, contents: []byte): bool` | create/truncate |
| `func appendString(p: string, contents: string): bool`, `appendBytes(p, contents: []byte): bool` | append (create if missing) |
| `func remove(p: string): bool`, `removeAll(p: string): bool` | delete |
| `func rename(oldPath: string, newPath: string): bool` | move/replace |
| `func copy(src: string, dst: string): bool` | copy file |
| `func mkdir(p: string): bool`, `mkdirAll(p: string): bool` | create dirs |
| `func list(p: string): []string` | child basenames |
| `func walk(p: string): []string` | all regular files recursively (full paths) |
| `func cwd(): string`, `tempDir(): string` | dirs |
| `func tempFile(prefix: string, suffix: string): string` | create empty temp file; `""` on failure |

### std/zip - backend

| Signature | Purpose |
| --- | --- |
| `type ZipEntry { name: string, data: []byte }` | entry |
| `func create(entries: []ZipEntry): []byte` | pack in memory; empty on error |
| `func extract(archive: []byte): []ZipEntry` | unpack; empty on invalid input |

### std/password - backend

Go module `golang.org/x/crypto@v0.31.0` (pinned automatically).

| Signature | Purpose |
| --- | --- |
| `func hash(plaintext: string): string` | Argon2id PHC string |
| `func verify(plaintext: string, hashed: string): bool` | constant-time Argon2id verify (any params) |
| `func needsRehash(hashed: string): bool` | params weaker than defaults / other algorithm |
| `func bcryptHash(plaintext: string, cost: int): string` | bcrypt |
| `func bcryptVerify(plaintext: string, hashed: string): bool` | bcrypt verify |

### std/s3 - backend

Go module `github.com/minio/minio-go/v7@v7.0.66`. Works with AWS S3, MinIO, R2, B2, Spaces.

| Signature | Purpose |
| --- | --- |
| `func Standard(endpoint: string, accessKey: string, secretKey: string, region: string): Client` | static-credential client (`region` may be `""`; `https://` or schemeless = TLS) |
| `type Client { raw: any, endpoint: string, region: string }` | client |
| `Client.put(bucket: string, key: string, data: []byte): bool` | upload |
| `Client.putString(bucket: string, key: string, data: string): bool` | upload text |
| `Client.putWithType(bucket: string, key: string, data: []byte, contentType: string): bool` | upload with MIME |
| `Client.get(bucket: string, key: string): option<[]byte>` | download |
| `Client.getString(bucket: string, key: string): option<string>` | download text |
| `Client.delete(bucket: string, key: string): bool` | delete |
| `Client.exists(bucket: string, key: string): bool`, `size(bucket, key): int` | stat |
| `Client.list(bucket: string, prefix: string): []string` | keys by prefix (recursive) |
| `Client.createBucket(bucket: string): bool`, `hasBucket(bucket): bool`, `deleteBucket(bucket): bool` | buckets |
| `Client.presignGet(bucket: string, key: string, expiresSeconds: int): string`, `presignPut(...)` | presigned URLs |

### std/http - backend

Inbound side: raw-wire handlers (`wire(transport: "raw") func h(req: http.Request, res: http.Response)`) and typed wire return shapes.

| Signature | Purpose |
| --- | --- |
| `type Request { raw: any }` | wraps Go `*http.Request` |
| `Request.query(name: string): string`, `queryAll(name: string): []any` | query string |
| `Request.cookie(name: string): string`, `header(name: string): string` | cookie/header (`""` if absent) |
| `Request.method(): string`, `path(): string` | request line |
| `Request.body(): string`, `bodyBytes(): []byte` | body |
| `Request.pathValue(name: string): string` | path param (`:id`) |
| `type Response { raw: any }` | wraps Go `http.ResponseWriter` |
| `Response.setStatus(code: int)` | status |
| `Response.setHeader(name: string, value: string)` (add), `setHeaderReplace(name, value)` (set) | headers |
| `Response.setCookie(name: string, value: string, maxAgeSeconds: int, httpOnly: bool, secure: bool, sameSite: string, cookiePath: string)` | cookie |
| `Response.writeText(body: string)`, `writeHtml(body: string)`, `writeJson(value: any)`, `writeBytes(data: []byte)` | write body |
| `Response.redirect(url: string, status: int)` | redirect |
| free-function forms: `query(req, name)`, `queryAll`, `cookie`, `header`, `method(req)`, `path(req)`, `body(req)`, `bodyBytes(req)`, `pathValue(req, name)`, `setStatus(res, code)`, `setHeader(res, ...)`, `setHeaderReplace`, `setCookie(res, ...)`, `writeText(res, body)`, `writeHtml`, `writeJson`, `writeBytes`, `redirect(res, url, status)` | same as methods |
| `func addCustomWireHandler(path: string, handler: func(Request, Response)): option<error>` | runtime raw handler; must run before server starts; first wins |
| `type CookieOpts { httpOnly: bool, secure: bool, sameSite: string, path: string, domain: string, maxAge: int }` | cookie flags |
| `func cookieOptions(httpOnly: bool, secure: bool, sameSite: string, path: string, maxAge: int): CookieOpts` | builder |
| `type SetCookieDir { name, value: string, opts: CookieOpts, clear: bool }` | cookie directive |
| `type Redirect { location: string, status: int = 302, cookies: []SetCookieDir }` | wire return: 3xx |
| `func redirectTo(url: string): Redirect`, `redirectWithStatus(url: string, status: int): Redirect` | build redirect |
| `type Html { body: string, status: int = 200, cookies }` | wire return: HTML |
| `func html(body: string): Html`, `htmlWithStatus(body: string, status: int): Html` | build HTML |
| `type File { data: []byte, filename: string, contentType: string, inline: bool, status: int = 200, cookies }` | wire return: file |
| `func file(data: []byte, filename: string, contentType: string): File` | attachment download |
| `func fileInline(data: []byte, contentType: string): File` | inline media |
| `type Status<T> { body: T, status: int = 200, cookies, headers: map<string, string> }` | wire return: JSON + status (frontend receives `{body, status}`) |
| `Redirect/Html/File/Status.setCookie(name: string, value: string, opts: CookieOpts): Self` | chainable cookie |
| `Redirect/Html.clearCookie(name: string): Self` | `Max-Age=-1` cookie |
| `Status.setHeader(name: string, value: string): Status<T>` | chainable header |

### std/oauth2 - backend

| Signature | Purpose |
| --- | --- |
| `type Provider { authorizationURL: string, tokenURL: string, userInfoURL: string, scopes: []string, usePKCE: bool = true }` | provider endpoints |
| `type Token { accessToken, refreshToken, tokenType: string, expiresIn: int, scope, idToken, raw: string }` | token response |
| `type Client { provider: Provider, clientId, clientSecret, redirectURI: string }` | configured client |
| `func client(provider: Provider, clientId: string, clientSecret: string, redirectURI: string): Client` | build client |
| `Client.authorizeURL(state: string, codeVerifier: string): string` | URL to redirect the browser to |
| `Client.exchange(code: string, codeVerifier: string): Token` | code -> token; empty `accessToken` on failure |
| `Client.refresh(refreshToken: string): Token` | refresh |
| `Client.userInfo(accessToken: string): option<any>` | userinfo JSON; `none` on failure |
| `func newCodeVerifier(): string` | PKCE verifier (43 chars) |
| `func codeChallenge(verifier: string): string` | S256 challenge |
| `func joinScopes(scopes: []string): string` | space-joined scopes |
| `func parseTokenResponse(resp: fetch.Response): Token` | parse token JSON |

### std/oauth2/presets - backend

| Signature | Purpose |
| --- | --- |
| `let discord: oauth2.Provider` / `func discordProvider(): oauth2.Provider` | scopes `identify email` |
| `let google: oauth2.Provider` / `func googleProvider(): oauth2.Provider` | `openid email profile` |
| `let github: oauth2.Provider` / `func githubProvider(): oauth2.Provider` | `read:user user:email` |
| `let microsoft: oauth2.Provider` / `func microsoftProvider(): oauth2.Provider` | `openid email profile` |

```sova
let c = oauth2.client(presets.discord, env.get("DISCORD_CLIENT_ID"), env.get("DISCORD_SECRET"), "https://my.app/cb")
let verifier = oauth2.newCodeVerifier()
let url = c.authorizeURL(random.hex(16), verifier)
let tok = c.exchange(code, verifier)
if tok.accessToken == "" { /* failed */ }
```

### std/oidc - backend

| Signature | Purpose |
| --- | --- |
| `type IdToken { sub, iss, aud: string, exp, iat: int, nonce, email: string, emailVerified: bool, name, picture: string, claims: map<string, any> }` | verified claims |
| `type Verifier { issuer: string, audience: string }` | per-provider verifier (JWKS discovered and cached) |
| `func verifier(issuer: string, audience: string): Verifier` | build verifier |
| `Verifier.verify(idToken: string): option<IdToken>` | RS256 signature + `iss`/`aud`/`exp`; `none` on any failure |
| `func parseIdToken(claims: map<string, any>): option<IdToken>` | claims map to IdToken |
| `func trimTrailingSlash(s: string): string` | helper |

## Libraries

Ported Go libraries live in the `ported-libraries` repo (one `sova.toml` per subdirectory). All are `on backend`; handles are typed `any`; Go module versions are pinned in the extern mappings, so no Go-side setup is needed.

```toml
[dependencies]
gorm               = { git = "https://github.com/sova-lang/ported-libraries", subdir = "gorm/core",        tag = "gorm-v0.1.0" }
"gorm/sqlite"      = { git = "https://github.com/sova-lang/ported-libraries", subdir = "gorm/sqlite",      tag = "gorm-sqlite-v0.1.0" }
"gorm/postgres"    = { git = "https://github.com/sova-lang/ported-libraries", subdir = "gorm/postgres" }
"gorm/annotations" = { git = "https://github.com/sova-lang/ported-libraries", subdir = "gorm/annotations" }
redis              = { git = "https://github.com/sova-lang/ported-libraries", subdir = "redis",            tag = "redis-v0.1.0" }
# local: gorm = { path = "../ported-libraries/gorm/core" }
```

### gorm (`import "gorm"`) - backend, wraps `gorm.io/gorm@v1.25.12`

Every chain step and terminal returns the (new) `db: any` handle; inspect with `lastError` / `rowsAffected`.

| Signature | Purpose |
| --- | --- |
| `func open(dialector: any): any` | connect (`none` on failure) |
| `func openWithConfig(dialector: any, config: any): any` | connect with config |
| `func newConfig(): any` | empty config map; keys `skipDefaultTransaction`, `prepareStmt`, `dryRun` (bool) |
| `func close(db: any): bool`, `ping(db: any): bool` | lifecycle |
| `func lastError(db: any): string` | last error message (`""` = ok) |
| `func rowsAffected(db: any): int` | rows affected |
| `func autoMigrate(db: any, models: []any): bool` | create/update tables from model instances |
| `func dropTable(db: any, models: []any): bool`, `hasTable(db: any, model: any): bool` | schema |
| `func create(db: any, value: any): any` | insert (fills PK) |
| `func createBatch(db: any, values: any, batchSize: int): any` | batch insert |
| `func save(db: any, value: any): any` | upsert all fields |
| `func update(db: any, column: string, value: any): any`, `updates(db: any, values: any): any` | partial update |
| `func deleteRecord(db: any, value: any): any` | delete |
| `func first(db: any, out: any): any`, `last(db: any, out: any): any` | single row into `out` |
| `func firstByID(db: any, out: any, id: any): any` | by primary key |
| `func find(db: any, proto: any): any` | all matching rows; pass `new T()`, cast result: `gorm.find(q, new User()) as []User` |
| `func count(db: any): int` | count matching rows |
| `func whereSql(db: any, query: string, args: []any): any`, `not(...)`, `or(...)`, `having(...)` | conditions (`?` placeholders) |
| `func order(db: any, value: string): any`, `groupBy(db, name)`, `limit(db, n: int)`, `offset(db, n: int)` | modifiers |
| `func selectColumns(db: any, columns: []any): any`, `distinct(db, column: string)` | projection |
| `func preload(db: any, association: string): any`, `joins(db: any, query: string): any` | relations |
| `func table(db: any, name: string): any` | target table |
| `func raw(db: any, sql: string, args: []any): any`, `scan(db: any, out: any): any` | raw query |
| `func exec(db: any, sql: string, args: []any): any` | raw statement |
| `func transaction(db: any, fn: func(tx: any): bool): bool` | closure tx; return false to roll back |
| `func begin(db: any): any`, `commit(tx: any): bool`, `rollback(tx: any): bool` | manual tx |
| `func savepoint(tx: any, name: string): bool`, `rollbackTo(tx: any, name: string): bool` | savepoints |

NOTE: docs show `gorm.find(db, outSlice)`; the code takes a prototype instance and returns the slice.

Drivers:

| Import | Signature | Wraps |
| --- | --- | --- |
| `gorm/sqlite` | `func open(dsn: string): any` | `github.com/glebarez/sqlite` (pure Go) |
| `gorm/postgres` | `func open(dsn: string): any`, `func openWithConfig(config: any): any` | `gorm.io/driver/postgres` (pgx) |

Models are ordinary Sova `type`s; column rules are Go struct tags via `@structTag("gorm", "...")`.

`gorm/annotations` (`import "gorm/annotations" using *`) - synth pack, backend-only, lowers to `@structTag`:

| Annotation | Lowers to |
| --- | --- |
| `@PrimaryKey` / `@AutoIncrement` / `@Pk` | `primaryKey` / `autoIncrement` / `primaryKey;autoIncrement` |
| `@Column(name: string)` | `column:<name>` |
| `@JSON(name: string)` | `json:"<name>"` |
| `@Ignore` | `-` |
| `@Index` / `@NamedIndex(idx: string)` | `index` / `index:<idx>` |
| `@Unique` / `@UniqueIndex` / `@NamedUniqueIndex(idx: string)` | `unique` / `uniqueIndex` / `uniqueIndex:<idx>` |
| `@NotNull` / `@Size(n: int)` / `@Default(value: string)` / `@Constraints(rules: string)` | `not null` / `size:<n>` / `default:<v>` / raw rules |
| `@Timestamps` (type) | injects `createdAt: int = 0`, `updatedAt: int = 0` |
| `@SoftDelete` (type) | injects `deletedAt: int = 0` |
| `@GormModel(table: string)` (type) | table tag + `column:<field>` on every field |

```sova
package app on backend
import "gorm"
import "gorm/sqlite"
import "gorm/annotations" using *

@Timestamps
type User {
    @Pk id: int = 0
    @Size(200) @NotNull name: string = ""
    @UniqueIndex email: string = ""
}

func main() {
    let db = gorm.open(sqlite.open("app.db"))
    if db == none { return }
    let _ = gorm.autoMigrate(db, [new User()])
    let u = new User()
    u.name = "Alice"
    let _ = gorm.create(db, u)
    let adults = gorm.find(gorm.limit(gorm.whereSql(gorm.table(db, "users"), "id > ?", [0]), 50), new User()) as []User
}
```

### redis (`import "redis"`) - backend, wraps `github.com/redis/go-redis/v9`

| Signature | Purpose |
| --- | --- |
| `func connect(url: string): any` | `redis://[:pw@]host:port/db`; `none` on parse error; lazy dial |
| `func connectAddr(addr: string, password: string, db: int): any` | explicit components |
| `func close(client: any): bool`, `ping(client: any): bool` | lifecycle / health |
| `func set(client: any, key: string, value: string, ttlSeconds: int): bool` | SET (`0` = no expiry) |
| `func setNX(client: any, key: string, value: string, ttlSeconds: int): bool` | SET if absent (lock primitive) |
| `func get(client: any, key: string): string` | GET (`""` if missing) |
| `func del(client: any, keys: []any): int` | delete keys, returns count |
| `func exists(client: any, key: string): bool` | EXISTS |
| `func expire(client: any, key: string, ttlSeconds: int): bool`, `ttl(client, key): int` (`-1` no TTL, `-2` no key) | TTL |
| `func incr(client: any, key: string): int`, `incrBy(client, key, delta: int): int`, `decr(client, key): int` | atomic counters |
| `func keys(client: any, pattern: string): []any` | KEYS glob (full scan; avoid in hot paths) |
| `func flushDB(client: any): bool` | FLUSHDB |
| `func publish(client: any, channel: string, message: string): int` | publish, returns receiver count |
| `func subscribe(client: any, channels: []any, handler: func(channel: string, payload: string)): any` | subscribe; handler runs on background goroutine; returns subscription |
| `func psubscribe(client: any, patterns: []any, handler: func(channel: string, payload: string)): any` | pattern subscribe |
| `func unsubscribe(subscription: any): bool` | close subscription |

RULE: Library handles never cross to the frontend; expose data through `wire` functions.

## Projects and sova.toml

Sources: `internal/cli/manifest.go`, `internal/cli/config.go`, `internal/services/pkgmgr/*`. Where the docs disagree with the code, the code wins.

### Project layout

```
my-app/
  sova.toml               # manifest (required for project mode)
  sova.lock               # written by sova install/add/remove/update; never edit
  src/main.sova           # [project].entry (must exist if set)
  src/**/*.sova           # every .sova file under the project root is compiled
  src/**/*.test.sova      # test files (convention; discovery is by `on test`, not by filename)
  web/index.html          # optional prod HTML shell ([serve].web_dir)
  .env, .env.<profile>... # optional, only read when [env].autoload = true
  .sova/deps/<pkg>/       # materialised dependencies (sova install)
  .sova/npm/              # npm cache: node_modules/, bindings/<alias>/<alias>.sova, .cache-key
  .sova/local-links.toml  # per-developer link overrides (sova link); never commit
  .sova/snapshots/        # testing.expectSnapshot files (<name>.snap.json)
  .sova/go.sum            # go.sum anchor copied into/out of .output
  .output/                # compiler output ([build].output_dir)
  dist/                   # sova build binaries (--dist)
```

RULE: source collection (`collectSources`). Every command that compiles finds its sources the same way:
- A positional `[file|dir]` argument overrides `[project].entry`.
- Entry is a file: the compiler walks up to the nearest `sova.toml` and then crawls that whole root. The entry file does not limit the build, but it must exist (`stat` error otherwise). With no `sova.toml` anywhere above it, only that single file is compiled.
- Entry is a directory: that directory is crawled.
- No entry: `[project].source_dir` (default `.`) is crawled. Zero files found is an error.
- The crawl skips directories whose name starts with `.` (`.sova`, `.output`, `.git`). It also skips nested directories that contain their own `sova.toml`, unless they are workspace members.
- `node_modules` and `dist` are not skipped by the crawl.

RULE: `sova init [name]` scaffolds `sova.toml`, `src/main.sova` (`on shared`, `func main() { print("hello, sova") }`) and `.gitignore` (`.sova/`, `.output/`, `dist/`).

### sova.toml schema

Two structs decode the same file: the CLI build manifest and the pkgmgr manifest. Unknown keys are ignored silently.

| Section.key | Type | Default | Meaning |
|---|---|---|---|
| `[package].name` | string | - | Package name. Also the import path a dependency is installed under. Required for `sova link` targets. |
| `[package].version` | string | `0.0.0` (path and workspace deps) | SemVer of this package |
| `[package].description` | string | "" | metadata |
| `[package].authors` | []string | [] | metadata |
| `[package].license` | string | "" | metadata |
| `[project].entry` | string | "" | Entry file or dir (see RULE above) |
| `[project].source_dir` | string | `.` | Crawl root when entry is empty |
| `[build].output_dir` | string | `.output` | Directory for emitted Go/JS |
| `[build].output_name` | string | `output` | Base name: `<name>.go`, `<name>.js`; also the `dist/` binary name |
| `[build.scss].command` | string | auto (`sass` on PATH) | Sass binary used for `@embed` of .scss/.sass |
| `[build.scss].enabled` | bool | true | `false` disables Sass preprocessing |
| `[[build.codegen]]` | array of tables | - | Pre-build shell steps (see below) |
| `[wire].port` | int | 8080 | Default listen port baked into the backend (env `WIRE_PORT` overrides it at runtime) |
| `[wire].host` | string | "" (all interfaces) | Default bind host (env `WIRE_HOST` overrides) |
| `[wire].session_secret` | string | "" | Session cookie HMAC secret (env `WIRE_SESSION_SECRET` overrides; empty means an insecure dev fallback plus a warning) |
| `[wire].session_grace_seconds` | int | 5 | Grace before a disconnected session is purged (env `WIRE_SESSION_GRACE` overrides) |
| `[serve].port` | int | 5173 | Port for `sova dev` / `sova run` (passed to the backend as `WIRE_PORT`) |
| `[serve].host` | string | "" | Bind host for dev/run |
| `[serve].strict_port` | bool | false | Fail instead of trying the next free port |
| `[serve].frontend` | bool | true | Parsed but unused (NOTE) |
| `[serve].web_dir` | string | `web` | Static dir in dev (`SOVA_WEB_DIR`). `<web_dir>/index.html` is the prod HTML shell. |
| `[env].autoload` | bool | false | Load dotenv files at compile time |
| `[env].files` | []string | `.env`, `.env.${profile}`, `.env.local`, `.env.${profile}.local` | Load order; later files override earlier ones |
| `[env].profile` | string | env `SOVA_PROFILE`, else `development` | Substituted for `${profile}` |
| `[env].public_prefix` | string | "" | Only loaded vars with this prefix are embedded into the JS bundle. Empty means none are. |
| `[dependencies]` | map name -> DepSpec | {} | Runtime deps |
| `[dev-dependencies]` | map name -> DepSpec | {} | Resolved only with `install --include-dev` / `add --dev` |
| `[overrides]` | map name -> DepSpec | {} | Replaces the spec for `name` anywhere in the graph (root manifest) |
| `[npm-dependencies]` | map alias -> NpmSpec | {} | npm packages, with auto-generated Sova bindings unless `bindings = false` |
| `[workspace].members` | []string (globs) | [] | Member dirs. A root with members is a workspace root. |
| `[workspace].default-members` | []string | [] | Parsed, unused |
| `[workspace].dependencies` | map name -> DepSpec | {} | Shared specs referenced by `{ workspace = true }` |

DepSpec is either a string or a table:

```
DepSpec   = VersionRange                               (* string form: index lookup *)
          | "{" field ("," field)* "}"
field     = version: string   (* SemVer constraint, Masterminds/semver v3 *)
          | git: string       (* repo URL *)
          | tag | branch | rev: string   (* git ref; precedence rev > tag > branch > version *)
          | path: string      (* local dir, relative to the manifest *)
          | subdir: string    (* package lives in a repo/path subdir; no "..", not root *)
          | workspace: bool   (* take the spec from [workspace.dependencies] *)
          | optional: bool    (* parsed, no effect *)
```

Source kind precedence: `workspace` > `path` > `git` > index (bare version).

NpmSpec is either a string `"<version>"` or `{ version, package = "<real npm name, default alias>", default = bool, bindings = bool }`.

RULE: a git dep with no ref resolves the `HEAD` branch. A `version` range on a git or index dep is matched against the repo's SemVer-shaped git tags (optional `v` prefix). The highest satisfying tag wins.

NOTE: constraints use Masterminds/semver v3, so a bare `1.2.3` means exactly `=1.2.3`, not `^1.2.3` as `Packages.md` claims. Use `^`/`~` explicitly. Supported forms: `^`, `~`, `=`, `>=` etc., `1.2.x`/`*`, comma or space for AND, `||` for OR.

```toml
[package]
name = "my-app"
version = "0.1.0"

[project]
entry = "src/main.sova"

[build]
output_name = "my-app"

[[build.codegen]]
name = "protos"
command = "protoc --sova_out=src/gen proto/*.proto"
inputs = ["proto"]
outputs = ["src/gen"]

[wire]
port = 8080
session_secret = "change-me"

[serve]
port = 5173

[env]
autoload = true
public_prefix = "PUBLIC_"

[dependencies]
strix = { path = "../strix/core" }
logger = { git = "https://github.com/me/logger", tag = "v1.0.0" }
http = "^1.2.0"

[npm-dependencies]
dayjs = "^1.11.0"
```

NOTE: keys the docs mention that do not exist in code: `[project].sources` (project-layout.md) and `[build.embed] max-bytes` (named in diagnostic ERR.SEM.0060). The `@embed` cap is hard-coded at 8 MiB and the `@asset` cap at 32 MiB.

RULE: dotenv values are baked into the Go binary in every mode, prod included. They are applied with `os.Setenv` only when the variable is not already set. Do not autoload secrets you would not ship.

### [[build.codegen]]

| Key | Type | Default | Meaning |
|---|---|---|---|
| `name` | string | `codegen[i]` | Label |
| `command` | string | required (a step without it is skipped with a warning) | Run through `sh -c` (`cmd /C` on Windows), cwd = source root, inherits env |
| `inputs` | []string | [] | Files or dirs (recursive mtime), relative to the source root |
| `outputs` | []string | [] | Files or dirs |
| `always` | bool | false | Run on every build |
| `manual` | bool | false | Skipped unless `sova generate --force` |

Staleness rules, checked in order:
1. `manual` set: skip.
2. `always` set: run.
3. No outputs: run.
4. An input is missing: run.
5. An output is missing: run.
6. No inputs: skip.
7. Newest input is newer than the oldest output: run.
8. Otherwise skip.

Steps run in declaration order. `sova build` and `sova generate` (auto mode) run them.

NOTE: the `generate` help text implies manual steps run by default. They do not: only `--force` runs `manual = true` steps.

### Dependencies, lockfile, links, indexes

RULE: import resolution for `import "x"` (package loader), first match wins:
1. `.sova/local-links.toml` entry `x`.
2. A workspace member whose `[package].name == x`.
3. `[dependencies].x.path` (+`subdir`).
4. `.sova/deps/x/`.
5. `<root>/x/` directory.
6. Any `.sova` file under the project that declares `package x`.

`std/...` imports come from the stdlib search path: `$SOVA_HOME/std`, `<exe dir>/std`, `<exe dir>/../std`, `./std`.

RULE: path deps and workspace members resolve directly at compile time. Git and index deps must be installed first (`sova install`). `sova build` does not run install.

`sova.lock` (TOML, `version = 1`, sorted by name):

```toml
# Auto-generated by sova. Do not edit by hand.
version = 1

[[package]]
name = "logger"
version = "1.0.0"                 # tag version, or [package].version, or "0.0.0-<shortsha>"
source = "git+https://github.com/me/logger"   # or "path+<abs>" or "workspace"
commit = "<sha>"                  # optional
subdir = "core"                   # optional
checksum = "<sha256>"             # optional; tree hash excluding .git/.sova
dependencies = ["dep version"]    # optional, "name version" strings
```

- `install --frozen` reproduces from the lockfile and errors if it is missing.
- `update` with no args deletes the lockfile and re-resolves everything.
- `update a b` drops a, b and their transitive lock entries, then re-resolves.

`.sova/deps/<name>` is wiped and re-staged on every install. Path and workspace packages are hardlinked or copied; cached git commits are staged from the cache. Packages with `/` in the name nest (`strix/dom` -> `.sova/deps/strix/dom`).

`sova link <path>` reads `[package].name` from `<path>/sova.toml` and writes `[links] name = "<abs path>"` to `.sova/local-links.toml`. Links take priority at compile time and are also staged on the next `sova install`. `sova unlink <name>` removes the entry.

`sova add <name> <spec>` parses `spec` as follows:
- Starts with `.` or `/`: `{path}`.
- Contains `://`, starts with `git@`, or starts with `github.com/`: `{git}`.
  - `url@<versionish>` gives `tag`.
  - `url#tag=..&branch=..&rev=..&subdir=..` sets those fields.
- Anything else: `{version}` (index).

The spec is merged into `[dependencies]` (or `[dev-dependencies]` with `--dev`), then install runs.

Global configuration lives in `$SOVA_HOME` (default `~/.sova`):

| Path | Meaning |
|---|---|
| `config.toml` | `indexes = ["<git url>", ...]` (default `https://github.com/sova-lang/index`), `cache_dir = "<dir>"` (default `$SOVA_HOME/cache`) |
| `index/<sha8 of url>/` | Shallow clones of index repos. Auto-refreshed after 24h; `sova index update` forces a refresh. |
| `cache/` | Bare git repos plus materialised commits |
| `tools/` | Auto-installed Delve |
| `std/` | Stdlib (installed by `sova upgrade` next to the exe) |

Index entry path:
- Unscoped: `packages/<first char>/<first two chars>/<name>.toml` (lowercased dirs).
- Scoped: `scopes/@<scope>/<name>.toml`.

Entry content: `git = "<url>"` (required), `description = "..."`. When several indexes are configured, later indexes win.

### npm dependencies

On `sova build`, `sova dev`, `sova run` and `sova test`, `[npm-dependencies]` from the root and its path deps are collected. The build then:
1. Writes a synthetic `package.json` in `.sova/npm` and runs `npm install`.
2. Generates Sova bindings for direct deps with ts2sova into `.sova/npm/bindings/<alias>/`, except for deps with `bindings = false`.
3. Adds those bindings as sources under `.sova-npm/<alias>/`.

The whole step is cached by `.cache-key`, and esbuild resolves imports from `.sova/npm/node_modules`.

## CLI

All commands below are top-level (`sova <cmd>`). `[file|dir]` overrides `[project].entry`. Exit code is non-zero on any error or diagnostic error.

| Command | Args | Flags (default) | Behavior |
|---|---|---|---|
| `init` | `[name]` | - | Scaffold into a new dir `name`, or into the cwd (package name = dir name). Refuses if a `sova.toml` exists. |
| `check` | `[file]` (file or dir) | - | Runs the check pipeline (no emit), prints diagnostics |
| `compile` | `[file]` | `-o/--out` (`.output`), `-n/--name` (`output`) | Full pipeline. Emits Go+JS to the out dir, always with debug info. No bundling, no go build. |
| `build` | `[file\|dir]` | `--dist` (`dist`), `--name` (`[build].output_name` = `output`), `--target os/arch[,..]` (host), `--strip` (true), `--with-debug-info` (false; sets strip false unless given) | Prod mode: codegen steps, npm deps, compile, stage `@embed`/`@asset`, esbuild bundle (minify) to `.output/assets`, HTML shell, `CGO_ENABLED=0 go build -trimpath` into `dist/<name>` (or `<name>-<os>-<arch>` for non-host or multi-target; `.exe` on Windows) |
| `run` | `[file\|dir]` | `--port` (5173), `--host`, `--strict-port` | Compile once (non-prod), then `go run .` in `.output` with `SOVA_DEV=1`, `WIRE_PORT/WIRE_HOST/SOVA_WEB_DIR` and `SOVA_DEV_BUNDLE`. Serves the frontend. No watch, no live reload (`SOVA_RELOAD_SIGFILE` is not set). |
| `dev` | `[file\|dir]` | `--port` (5173), `--host`, `--strict-port` | Watch `.sova`/`.toml` (+ embed sources), 80ms debounce, recompile, restart backend, browser reload via sigfile (`SOVA_DEV=1`, `SOVA_RELOAD_SIGFILE`) |
| `test` | `[file\|dir]` | see Testing | Run tests |
| `fmt` | `[paths...]` | `-w/--write` (true), `-l/--list`, `-d/--diff` | No paths: stdin to stdout. Paths: files or dirs of `.sova`. |
| `generate` | - | `--force` | Run `[[build.codegen]]` steps (auto staleness; `--force` runs all, manual included) |
| `install` | - | `--frozen`, `--offline`, `--include-dev` | Resolve, write `sova.lock`, materialise `.sova/deps` |
| `add` | `<name> <spec>` | `--dev` | Add the dep to the manifest, then install |
| `remove` | `<name>` | - | Remove from the manifest, then install |
| `update` | `[name...]` | - | Re-resolve all or the named deps (+ transitive) |
| `outdated` | - | - | For `git+` lock entries: list current vs highest remote SemVer tag (`*` marks drift) |
| `link` | `<path>` | - | Local override, written to `.sova/local-links.toml` |
| `unlink` | `<name>` | - | Remove the override |
| `index update` | - | - | Force-refresh all index clones |
| `lsp` | - | `--stdio`, `--log <file>`, `--check <path>` (one-shot diagnostics, then exit), `--clientProcessId`, `--node-ipc`/`--socket` (accepted, unsupported) | Language server on stdio |
| `debug` | - | `--project`, `--output-dir` (`.output`), `--dlv`, `--auto-install-dlv`, `--browser`, `--headed` | Unified DAP (frontend+backend) on stdio |
| `debug backend` | - | `--project`, `--output-dir`, `--dlv`, `--auto-install-dlv` | DAP proxy over `dlv dap` |
| `debug frontend` | - | `--browser`, `--headed` | DAP to CDP (Chromium) |
| `debug repl` | - | `--url` (required), `--project`, `--output-dir`, `--browser`, `--headed` (true) | Sova expression REPL on a paused browser frame |
| `debug verify-sourcemap` | `<path>` | `--samples` (50), `--seed` (0) | Source map round-trip coverage report |
| `synth list` | `[file\|dir]` | - | List `synth` decls (target kind + params) |
| `synth check` | `[file\|dir]` | - | Parse, register and expand synths; diagnostics only |
| `synth expand` | `[file\|dir]` | `--out <dir>`, `--file <relpath>` | Print or write the Sova source after synth expansion and annotation folding |
| `doctor` | - | - | Probe go, node (>=18), npm, git. Non-zero exit if a required tool is missing. |
| `upgrade` | - | `--check`, `-f/--force` | Download the latest GitHub release (binary + std) |
| `version` | - | `-s/--short` | Version, commit, host toolchain |
| `completion` | `<shell>` | - | Cobra shell completion |

Environment variables read by the CLI and runtime:

| Var | Read by | Meaning |
|---|---|---|
| `SOVA_HOME` | CLI, stdlib lookup | Home dir (default `~/.sova`) |
| `SOVA_PROFILE` | dotenv | Profile when `[env].profile` is unset |
| `WIRE_PORT`, `WIRE_HOST` | backend binary | Listen address (default `[wire].port`/`[wire].host`) |
| `WIRE_SESSION_SECRET` | backend binary | HMAC secret |
| `WIRE_SESSION_GRACE` | backend binary | Grace seconds |
| `SOVA_WEB_DIR` | dev backend | Static web dir, absolute (set by `sova dev` and `sova run`) |
| `SOVA_DEV_BUNDLE` | dev backend | Absolute path of the frontend bundle `.output/<output_name>.js` served as `/__sova/runtime.js` (set by `sova dev` and `sova run`). Without it the backend looks for `output.js`. |
| `SOVA_DEV`, `SOVA_DEV_ORIGIN`, `SOVA_RELOAD_SIGFILE` | dev backend | Dev mode wiring. `sova dev` sets all three. `sova run` sets only `SOVA_DEV`. The live reload script is injected only when `SOVA_RELOAD_SIGFILE` is set. |

NOTE: documented but nonexistent:
- `sova new` (use `init`), `sova clean`.
- `build --prod`, `--backend-only`, `--frontend-only` (`build` is always prod).
- `dev --no-reload`.
- `install --update`.
- `test --no-tag`, `--format json`, `--junit`, `--frontend-only` (use `--json`, `--side js`).

NOTE: deployment.md claims `dist/` contains `output.html` and `assets/`. The code puts only the binary(ies) in `dist/`; assets and the HTML shell live in `.output/assets/` and are embedded in the binary.

NOTE: `build --name` help says the default is `sova-app`. Because `output_name` defaults to `output`, the binary is actually `dist/output`.

## Testing

### File and discovery rules

- RULE: a test file is any `.sova` file whose header side is `on test` (for example `package app/tests on test`). The `.test.sova` suffix is convention only.
- RULE: in non-test builds, `on test` files are parsed and type-checked but never emitted. In test mode (`sova test`) they are emitted into both the Go and the JS output, alongside shared code.
- RULE: test files live in a normal package and can use that package's symbols, including `_private` ones.
- RULE: `sova test` runs the tests of the project it is started in. The `on test` files of its dependencies (path, git, index and workspace members) are not loaded, so a consumer never runs or compiles a library's tests.
- RULE: the `test_discovery` pass collects tests only from the file top level and nested `group` bodies.

### Syntax (from Sova.g4)

```
testDecl     = "test" STRING ["parallel"] [tagList] block
groupDecl    = "group" STRING ["parallel"] [tagList] "{" groupItem* "}"
groupItem    = testDecl | groupDecl | setupStmt | teardownStmt
tagList      = "tag" ":" STRING ("," STRING)*
setupStmt    = ("setup" | "setupAll") block
teardownStmt = ("teardown" | "teardownAll") block
assertStmt   = "assert" expr
asSession    = "asSession" ["(" [STRING] ")"] block
```

Order is fixed: `parallel` comes before `tag:`. Example `test "x" parallel tag: "a", "b" { }`.

### Semantics

| Construct | Semantics |
|---|---|
| `test "n" { }` | One test. Full name is `Group > Sub > n` (groups joined with ` > `). |
| `group "g" { }` | Namespaces tests. Nests. Tags and `parallel` are inherited by contained tests. |
| `setup { }` / `teardown { }` | Run before/after EACH test in the enclosing scope (file top level = every test in the file; group = tests in the group and its subgroups) |
| `setupAll { }` / `teardownAll { }` | Run once per owning scope (file or group), before the first / after the last test in it |
| `parallel` | Go driver: parallel tests run concurrently, non-parallel ones serially. JS: concurrency also needs the `--parallel` flag. |
| `assert expr` | Soft assertion. On false it records a failure and the test continues. The report shows the location, source text, `lhs`/`rhs` for comparison operators (`== != < <= > >=`) and the values of referenced variables. Each operand is evaluated exactly once, so side effects in an assert run once and the report shows the values the comparison used. |
| `asSession("name") { }` | Go side: switches the current session `@` to the named test session for the block, then restores the previous one. `asSession { }` / `asSession() { }` uses name `""`. JS side: the block runs as a plain IIFE (no session switch). |
| `testing.failNow(msg)` | Hard abort of the current test |

NOTE: advanced/testing.md shows `setup { }` inside a test body. Discovery does not collect that form, so put setup and teardown at file or group level. The docs also show `test "x" on backend { }`, which the grammar does not support: side pinning per test does not exist (use `--side`).

Working example (verified with `sova test`, `--side js`, `--side both`):

```sova
package t1 on test

let counter = 0

setup {
    counter = 0
}

test "add works" tag: "fast" {
    assert add(2, 3) == 5
}

group "suite" parallel tag: "slow" {
    setupAll {
        counter = 10
    }

    teardown {
        counter = 0
    }

    test "nested" {
        assert add(1, 1) == 2
    }
}
```

### Runtimes

| `--side` | Runtime | Notes |
|---|---|---|
| `go` (default) | `go build -o sovatest .` in `.output`, run `./sovatest` (`GOWORK=off`) | Real backend linked in. `--debug` builds with `-N -l` and runs under Delve (auto-installed). |
| `js` | goja (pure Go JS) per test, calling `__sovaJSTestRun(name)` | No event loop: a test promise that does not settle synchronously fails. Use `--browser` for async wire round trips. |
| `js` + `--browser` | Headless Chromium via go-rod, bundle served from an in-process httptest server | `--headed` shows the window. `--with-backend` (implies `--browser`) also compiles in normal mode, spawns the backend on a random port and reroutes the WS client. |
| `both` | JS first, then Go | Returns the JS error first if both fail |

### Flags and filters

| Flag | Semantics |
|---|---|
| `--filter s` | Substring (case-sensitive) of the full name |
| `--tag t` | Exact match against the test's own plus inherited tags (single value) |
| `--only path` | Suffix match on the test's source filename |
| `--json` | Line-delimited JSON on stdout: `{"name","file","side":"go"\|"js","status":"pass"\|"fail","durationMs"[, "panic"][, "failures"]}` |
| `--parallel` | JS tests run concurrently |
| `--no-color` | No-op |
| `--browser`, `--headed`, `--with-backend`, `--debug` | See the runtimes table |

When nothing matches, the runner prints `no tests match --<flag> "<value>"` or `no tests discovered` and exits 0.

Output is `PASS|FAIL  <full name>  (<ms>ms)`, followed by `N passed, M failed`. Exit code is 1 on any failure.

Runner environment variables (set automatically or by the user):
- `SOVA_TEST_FILTER`, `SOVA_TEST_JSON=1`, `SOVA_TEST_ALLOWED` (newline-separated full names).
- `SOVA_TEST_SNAPSHOT_DIR` (default `<project>/.sova/snapshots`).
- `SOVA_TEST_SNAPSHOT_CI` (non-empty: a missing snapshot fails instead of being created).

### std/testing API (`import "std/testing"`, `on shared`; backend bodies are no-ops outside the test harness)

| Function | Signature | Meaning |
|---|---|---|
| `disconnect` | `()` | Simulate a WS drop for the current session (session record kept) |
| `advanceTime` | `(seconds: float)` | Advance the mocked clock and fire `after`/`every` timers |
| `awaitWires` | `()` | Wait until issued wire calls resolve (JS: no-op) |
| `currentSessionId` | `(): string` | Current session id, or "" |
| `mockTime` | `(unixSecs: int)` | Pin the mocked clock |
| `useRealTime` | `()` | Back to the host clock |
| `mockRandom` | `(seed: int)` | Seed the mocked PRNG |
| `useRealRandom` | `()` | Real entropy (JS: no-op) |
| `random` | `(): int` | Next value from the mocked PRNG |
| `mock` | `(name: string, returnValue: any)` | Register a returning mock |
| `mockVoid` | `(name: string)` | Register a recording-only mock |
| `mockCall` | `(name: string, arg: any): any` | Invoke a mock |
| `mockCallCount` | `(name: string): int` | Calls since the last reset |
| `mockLastArgs` | `(name: string): []any` | Last args |
| `mockReset` | `()` | Clear all mocks |
| `expectEqual` | `(actual: any, expected: any): bool` | JSON-equality |
| `expectContains` | `(haystack: any, needle: any): bool` | String or slice contains |
| `expectThrows` | `(fn: func()): bool` | Did `fn` throw/panic |
| `expectSnapshot` | `(name: string, value: any): bool` | Compare with `<snapdir>/<name>.snap.json`; created on first run |
| `expectCompileError` | `(src: string): bool` | Backend only (JS returns false) |
| `expectCompileOutput` | `(src: string, marker: string): bool` | Backend only |
| `failNow` | `(message: string)` | Abort the test |
| `signSessionId` | `(id: string): string` | Signed cookie value |
| `verifySessionId` | `(token: string): bool` | Cookie check |
| `sessionExists` | `(id: string): bool` | Registry lookup |

Usage: `assert testing.expectEqual(xs, [1, 2])`.


NOTE: advanced/testing.md says `advanceTime(ms)`; the code takes seconds (float). The concept design in Testing.md (Playwright via `testing.useBrowser()`, `testing.expect(..).toMatchSnapshot()`) is not implemented: STATUS: planned / superseded by `--browser` and `expectSnapshot`.

## Debugging and LSP

### Debug artifacts

| Artifact (in `.output/`) | Emitted when | Purpose |
|---|---|---|
| `output.js.map` | non-prod compile, or `build --with-debug-info` | Source Map v3, Sova to JS |
| `output.js.sova-debug.json` | same | JS sidecar: symbols, scopes, types, reactive fields, wire calls (used for demangling) |
| `output.go.sova-debug.json` + `//line` pragmas in `output.go` | same | Go sidecar. dlv maps breakpoints to `.sova` via DWARF. |

`compile`, `run`, `dev` and `test` always emit debug info. `build` emits it only with `--with-debug-info`, which also adds `-gcflags=all=-N -l` and disables strip.

### `sova debug` (DAP on stdio)

Launch args:

```json
{ "type": "sova", "request": "launch",
  "frontend": { "url": "http://localhost:5173/", "projectRoot": "${workspaceFolder}" },
  "backend":  { "mode": "exec", "program": "${workspaceFolder}/dist/output" } }
```

- Threads: frontend is thread id 1. Backend goroutine N has thread id N+10000.
- `setBreakpoints` is broadcast and whichever side owns the source places the breakpoint. Thread-scoped requests are routed by threadId.
- Wire correlation: frontend wire calls send the header `X-Sova-Wire-Trace: <uuid>`, and the mux logs paired pauses as `[wire=<id>] frontend paused ... <-> backend paused ...`.
- Custom DAP requests: `sovaReactiveFields` (static catalogue of `@reactive` fields) and `sovaComposableTree` (evaluates `globalThis.__strixDebugTree()`, returns `{installed, tree}`).
- Custom event: `sova-reactive-change` `{side, owner, field, oldVal, newVal}`.
- Variables, stack and evaluate use Sova names and types. REPL commands: `.help .pause .continue .frame .quit/.exit`; any other input is evaluated as a Sova expression.
- Requirements: Chromium/Chrome (auto-detected or `--browser`) and Delve (on PATH, in `$SOVA_HOME/tools`, or via `--auto-install-dlv`).
- STATUS: planned: step-into-wire-call, break-on-reactive-mutation UI, Strix tree hook, post-mortem/reverse debugging.

### LSP (`sova lsp`, server name `sova-lsp`)

| Capability | Notes |
|---|---|
| textDocumentSync | Incremental; open/close/save |
| diagnostics | Push (debounced 250ms) plus pull `textDocument/diagnostic` |
| hover | Signature plus doc comments (`///`, `/** */`; tags `@param @returns/@return @example @deprecated @since @see`) |
| definition, typeDefinition, implementation, references, documentHighlight | Including the stdlib (opens real `std/` files) |
| documentSymbol, workspaceSymbol, foldingRange, selectionRange | |
| completion | Triggers `.` `@` `"`; resolve supported; side-aware (frontend files do not see backend-only symbols; wired symbols are visible on both sides); CSS class completion |
| signatureHelp | Triggers `(` `,` |
| rename | With prepareRename |
| formatting, rangeFormatting | Same engine as `sova fmt` |
| semanticTokens | full (+delta), range |
| callHierarchy, typeHierarchy | |
| inlayHint | Types and parameter names |
| codeLens | `Run` (`sova.runMain`) on main, `Run test` (`sova.runTest`) on tests, reference counts, wire/caller counts |
| codeAction | quickfix (remove unused variable/import, `Add import "<path>"`, `Make "<x>" a wire function` / `a wired <kw>`), `source.organizeImports`, `refactor.extract` (to function, to variable) |

Settings (`workspace/didChangeConfiguration`, section `sova`):
- `inlayHints.types` (true)
- `inlayHints.parameterNames` (true)
- `codeLens.references` (true)
- `codeLens.wire` (true)
- `diagnostics.unused` (true)
- `diagnostics.delay` (ms, 250)

The VS Code extension `DasDarki.sova` uses `sova.serverPath` and `sova.trace.server`.

## Compiler Pipeline

### Data flow

```
.sova text -> ANTLR4 parse (Sova.g4, internal/parser, generated)
           -> HIR via ir/visitor.go (PreparsedFile per file, grouped into PackageContext by `package` path)
           -> resolveImports (fixpoint: loader adds imported packages' sources)
           -> PassManager (topological by Requires(), in the listed order)
           -> emit_go (jennifer)  -> .output/<name>.go (+ go.mod, dev_helpers.go | prod_helpers.go, go.sum)
           -> emit_js (jsgen)     -> .output/<name>.js (+ .js.map)
           -> [build only] esbuild bundle -> .output/assets/, index.html shell -> go build -> dist/
```

IR (`internal/ir`):
- `node*.go`: Stmt/Expr/Decl/Type/Wire/Annotation nodes.
- `symbol.go`: symbol arena and scope graph.
- `type.go`: TypeTable/TypID.
- `base.go`: NodeID/SymID/ScopeID allocators, PreparsedFile, PackageContext.
- `synth.go`, `clone.go`, `walker.go`, `metadata.go`.

The CompilerContext owns the global allocators, the TypeUniverse, the NameMap and a `Cache` map shared by passes (for example `build_config`, `test_registry`).

Pass scopes: `PerBuild` (once), `PerPackage` (once per package), `PerFile`.

RULE: a pass with `NoErrors=true` aborts the pipeline when the bag already has errors (`cannot run pass X: diagnostics bag has errors`). A panic inside a pass becomes ERR.INT.0003, unless errors already exist, in which case the pass aborts silently.

Codegen side routing:
- Go receives files that are `on backend`, `shared`, or have no side.
- JS receives files that are `on frontend`, `shared`, or have no side.
- `on test` files go to both sides, in test mode only.
- Everything else lands in a "trans" package used for cross-side stubs (wires).
- All Sova packages flatten into ONE Go file and ONE JS file with mangled names.

### Passes (compile order)

| # | Pass | Scope | Requires | NoErr | Purpose |
|---|---|---|---|---|---|
| 1 | resolve_libs | Build | - | n | Placeholder (no-op) |
| 2 | check_imports | Build | resolve_libs | n | Side compatibility of imports (ERR.SEM.0034) |
| 3 | expand_synths | Build | check_imports | n | Expand custom annotations (`synth`) |
| 4 | inline_mixins | Package | resolve_libs | n | Inline mixin fields and methods into types |
| 5 | bind_declare | Package | resolve_libs, inline_mixins | n | Declare symbols in scopes |
| 6 | resolve_names | Package | bind_declare | n | Bind references to symbols |
| 7 | resolve_typerefs | Package | bind_declare | n | Resolve type references |
| 8 | precompute_signatures | Package | resolve_typerefs | n | Function/method signatures |
| 9 | analyze_wire | Build | resolve_typerefs | n | Wire routes, transports, param bindings |
| 10 | infer_types | Package | resolve_names, resolve_typerefs, precompute_signatures | n | Type inference and checking (largest pass) |
| 11 | analyze_externs | Package | infer_types | n | Extern bindings, sides |
| 12 | check_sides | Build | infer_types | n | Cross-side references (ERR.SEM.0074) |
| 13 | aggregate_extern_modules | Build | analyze_externs | y | Collect Go module pins for go.mod |
| 14 | analyze_shared_members | Package | analyze_externs, fold_annotations | n | `shared` members on types |
| 15 | analyze_composables | Package | infer_types | n | Types mixing in Composable |
| 16 | fold_annotations | Package | infer_types | n | Constant-fold annotation args |
| 17 | resolve_embeds | Build | fold_annotations | n | `@embed` files (8 MiB cap, Sass) |
| 18 | resolve_assets | Build | fold_annotations | n | `@asset` files (32 MiB cap, image transforms) |
| 19 | propagate_async | Build | infer_types | n | Async coloring and lifting |
| 20 | populate_builtins | Build | infer_types | n | Bind `std/__globals__` intrinsics |
| 21 | init_order | Build | infer_types | n | Top-level initialization order (ERR.SEM.0003) |
| 22 | mangle | Package | infer_types | y | Codegen names |
| 23 | detect_unused | Package | mangle | y | Sets the SF_Unused flag (no CLI diagnostic) |
| 24 | compute_reachability | Build | mangle | y | Tree-shake from roots |
| 25 | emit_go | Build | mangle | y | Go backend |
| 26 | emit_js | Build | mangle | y | JS backend |
| - | test_discovery | Build | resolve_typerefs | n | Test pipeline only: build the TestEntry registry (runs before init_order) |

Pipelines:
- `compile`: 1-26.
- `check` (`sova check`, `lsp`, `synth check`): 1-19, no emit.
- `test`: compile plus `test_discovery`, with TestMode on.

## Diagnostics

Format: `<LEVEL>.<CAT>.<NNNN>`.
- LEVEL: `ERR`, `WRN`, `INF`.
- CAT: `SYN`, `SEM`, `TYP`, `EMT`, `INT`.
- NNNN: per-category counter in declaration order in `internal/diag/codes.go`.

CLI rendering: `error[ERR.SEM.0002]: Undeclared symbol: y` then ` --> file:line:col` and a caret snippet. The LSP sends `code = ID`, `source = "sova"`.

Every compiler code is an error (no WRN/INF codes are defined; no EMT codes exist). The bag removes duplicates, and once a real error exists it drops cascade type errors whose message contains `<unresolved>`.

LSP-only diagnostics:
- `unused-variable`, `unused-import` (Hint, tag Unnecessary, source `sova`).
- `unknown CSS class` (Warning, source `sova-lsp`, no code).

| Code | Name | Meaning |
|---|---|---|
| ERR.INT.0001 | PreparsingFailed | Preparse produced no valid HIR |
| ERR.INT.0002 | VisitorPanic | Internal error while building HIR (usually after a syntax error) |
| ERR.INT.0003 | PassPanic | Internal error in pass '%s' |
| ERR.SYN.0001 | UnexpectedEOF | Unexpected end of file |
| ERR.SYN.0002 | UnexpectedToken | Unexpected token |
| ERR.SYN.0003 | InvalidOperator | Invalid operator |
| ERR.SYN.0004 | InvalidLiteral | Invalid literal, expected X |
| ERR.SYN.0005 | NotAStatement | Expression is not a statement (only calls, assignments, increments) |
| ERR.SEM.0001 | Redeclaration | Symbol already declared in scope |
| ERR.SEM.0002 | UndeclaredSymbol | Undeclared symbol |
| ERR.SEM.0003 | TopLevelCycle | Cyclic top-level initialization |
| ERR.SEM.0004 | InvalidControlFlowDepth | break/continue depth must be an integer >= 1 |
| ERR.SEM.0005 | UnreachableCode | Unreachable code |
| ERR.SEM.0006 | MissingWhenDefault | `when` missing default (declared, never reported) |
| ERR.SEM.0007 | SharedExternRequiresBothSides | Extern in a shared file needs `frontend` and `backend` mappings |
| ERR.SEM.0008 | InterfaceNotImplemented | `implements I` but a method is missing |
| ERR.SEM.0009 | InterfaceMethodSigMismatch | Method signature does not match the interface |
| ERR.SEM.0010 | MixinNotFound | Unknown mixin |
| ERR.SEM.0011 | MixinFieldTypeConflict | Field type conflicts with a mixin field |
| ERR.SEM.0012 | AsyncInSyncContext | Async call cannot be lifted here |
| ERR.SEM.0013 | WireOnShared | `wire` func in an `on shared` file |
| ERR.SEM.0014 | WireNonTransferableType | Interface/unconstrained generic/func type crosses a wire |
| ERR.SEM.0015 | WireRouteConflict | Wired route collides with another function |
| ERR.SEM.0016 | SessionOutsideWired | `@` used in a build without any wire |
| ERR.SEM.0017 | SessionOnFrontend | `@` used on the frontend |
| ERR.SEM.0018 | WireVarNeedsType | Wired var/const needs an explicit type |
| ERR.SEM.0019 | UnknownWireRuleset | Unknown wire ruleset |
| ERR.SEM.0020 | ReactiveOnConst | `@reactive` on a `const` |
| ERR.SEM.0021 | FrontendWireOffSession | Frontend wire must be called via `@.f()`, `session.f()` or `sessions.broadcast().f()` |
| ERR.SEM.0022 | WireInvalidTransport | transport not in http/ws/sse/raw |
| ERR.SEM.0023 | WireTransportSideMismatch | Backend wires: http/ws/raw; frontend wires: ws/sse |
| ERR.SEM.0024 | WireRawBadSignature | raw wire needs exactly 2 params (req, res) |
| ERR.SEM.0025 | WireRawBadParamType | raw params must be `http.Request`, `http.Response` |
| ERR.SEM.0026 | WireRawBadReturn | raw wire must not return a value |
| ERR.SEM.0027 | WireConflictingParamBinding | More than one of @query/@path/@header/@cookie/@body on a param |
| ERR.SEM.0028 | WirePathParamMissing | `@path` param has no `:name` placeholder |
| ERR.SEM.0029 | AnnotationNotConst | Annotation arg is not a compile-time constant |
| ERR.SEM.0030 | ExternTypeInSharedFile | Extern type/interface in a shared file |
| ERR.SEM.0031 | ExternTypeWrongSide | Extern type used from the wrong side |
| ERR.SEM.0032 | ExternModuleVersionConflict | Conflicting `@version` pins for a Go module |
| ERR.SEM.0033 | ExternModuleVersionInvalid | Invalid Go module version pin |
| ERR.SEM.0034 | ImportSideMismatch | Importing a package from an incompatible side |
| ERR.SEM.0035 | CastNotAllowed | `as` between incompatible types |
| ERR.SEM.0036 | CastFromOption | Cast from option without unwrapping (`!` or `??`) |
| ERR.SEM.0037 | ImplicitAnyNarrowing | Implicit `any` to T conversion (declared, never reported) |
| ERR.SEM.0038 | PrivateFieldAccess | Private field accessed outside its own methods |
| ERR.SEM.0039 | PrivateSymbolAccess | `_name` used outside its package |
| ERR.SEM.0040 | TagAnnotationMalformed | `@structTag` needs 2 string args |
| ERR.SEM.0041 | SharedFieldNonTransferable | `shared` field has a non-transferable type |
| ERR.SEM.0042 | SharedReferencesBackendField | Shared method uses a non-shared field |
| ERR.SEM.0043 | SharedReferencesBackendMethod | Shared method calls a non-shared method |
| ERR.SEM.0044 | SharedReferencesBackendSymbol | Shared method references a disallowed symbol |
| ERR.SEM.0045 | SharedReferencesBackendPackage | Shared method calls a non-shared package function |
| ERR.SEM.0046 | SharedSignatureNonTransferable | Shared member signature is not transferable |
| ERR.SEM.0047 | InterfaceSharedMethodNotShared | Implementation of a shared interface method lacks `shared` |
| ERR.SEM.0048 | SynthDuplicateName | Duplicate synth name (global namespace) |
| ERR.SEM.0049 | SynthTargetMismatch | Synth used on the wrong target kind |
| ERR.SEM.0050 | SynthArgCountMismatch | Synth arg count mismatch |
| ERR.SEM.0051 | SynthRecursionLimit | Synth expansion recursion limit hit |
| ERR.SEM.0052 | SynthUnknownBind | Unknown bind in synth body |
| ERR.SEM.0053 | SynthUnknownMember | `for .. in bind.X`: X not fields/methods/ctors/params |
| ERR.SEM.0054 | SynthMemberOnNonType | `emit` member outside an `on type` synth |
| ERR.SEM.0055 | SynthSideMismatch | Synth side incompatible with the file side |
| ERR.SEM.0056 | EmbedNotConst | `@embed` on a `let` |
| ERR.SEM.0057 | EmbedBadType | `@embed` type must be string or []byte/bytes |
| ERR.SEM.0058 | EmbedBadPath | `@embed` path not a relative string literal |
| ERR.SEM.0059 | EmbedFileNotFound | `@embed` file missing (or is a directory) |
| ERR.SEM.0060 | EmbedFileTooLarge | `@embed` over 8 MiB |
| ERR.SEM.0061 | EmbedPathEscapesProject | `@embed` path outside the project |
| ERR.SEM.0062 | EmbedSassUnavailable | .scss/.sass embed without `sass` |
| ERR.SEM.0063 | EmbedSassFailed | Sass compile failed |
| ERR.SEM.0064 | AssetNotConst | `@asset` on a `let` |
| ERR.SEM.0065 | AssetBadType | `@asset` type must be string |
| ERR.SEM.0066 | AssetBadPath | `@asset` path not a relative string literal |
| ERR.SEM.0067 | AssetFileNotFound | `@asset` file missing |
| ERR.SEM.0068 | AssetFileTooLarge | `@asset` over 32 MiB |
| ERR.SEM.0069 | AssetPathEscapesProject | `@asset` path outside the project |
| ERR.SEM.0070 | AssetBadArg | Invalid `@asset` argument |
| ERR.SEM.0071 | AssetTransformFailed | Image transform failed |
| ERR.SEM.0072 | ReactiveMethodCollision | Method clashes with `set<F>`/`observe<F>` generated for an `@reactive` field |
| ERR.SEM.0073 | ImportNotResolved | Import cannot be resolved |
| ERR.SEM.0074 | CrossSideReference | Symbol from the other side used without `wire` |
| ERR.SEM.0075 | WireUnknownOption | Unknown wire option name |
| ERR.SEM.0076 | WireOptionInvalidValue | Wire option value is not a literal of the expected kind |
| ERR.SEM.0077 | ConstReassignment | Assignment to a `const` |
| ERR.SEM.0078 | UnknownAnnotation | Annotation is neither a built-in nor a registered synth |
| ERR.SEM.0079 | SynthOutsideSynthFile | `synth` declared outside an `on synth` file |
| ERR.TYP.0001 | TypeMismatch | Expected X, got Y |
| ERR.TYP.0002 | TypeNotIndexable | Type is not indexable |
| ERR.TYP.0003 | UnknownType | Unknown type |
| ERR.TYP.0004 | FuncParamMismatch | Function parameter type mismatch |
| ERR.TYP.0005 | TypeInferenceFailed | Could not infer a type |
| ERR.TYP.0006 | OptionReturnMismatch | Non-none returns have incompatible types |
| ERR.TYP.0007 | InvalidGuardOptionUnwrap | `guard` unwrap of a non-variable option |

NOTE: numbering was checked against the installed binary (`ERR.TYP.0001` TypeMismatch, `ERR.SEM.0002` UndeclaredSymbol). Inserting a code in `codes.go` renumbers every later code in that category, so treat the numbers as tied to the version.

NOTE: the installed `sova` is v0.2.0 (commit 1cbb27c, built 2026-10-13). Its `--help` output matched the flags in the current source.

