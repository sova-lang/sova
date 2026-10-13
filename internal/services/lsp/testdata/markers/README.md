# LSP marker tests

Each `.txtar` archive is a small workspace. `TestMarkers` writes it to a temp directory, starts the language server over an in-memory pipe, opens every `.sova` file, waits for the diagnostics run of the final snapshot and then executes the markers. Modelled on gopls' `internal/test/marker`.

Markers live in line comments: `//@name(args), other(args)`. A string argument used as a pattern is searched in the code part of the same line (before `//@`); the match start is the position, the match end is the cursor for completion. Positions are converted to UTF-16 independently of the server's mapper.

| Marker | Meaning |
| --- | --- |
| `loc(name, "pattern")` | Defines a named location. Evaluated before all other markers, so it can be referenced from anywhere. |
| `hover("pattern", "substring")` | Hover at the pattern contains the substring. |
| `def("pattern", name)` | Definition at the pattern includes the named location. |
| `refs("pattern", names...)` | References (declaration included) equal exactly the named locations. |
| `diag("pattern", "substring")` | A diagnostic starts at the pattern and its message contains the substring (case-insensitive). |
| `complete("pattern", "label"...)` | Completion at the end of the pattern offers every label. |

Every error diagnostic must be claimed by a `diag` marker, otherwise the test fails.

Run with `go test ./internal/services/lsp -run TestMarkers` (single archive: `-run TestMarkers/unicode`).
