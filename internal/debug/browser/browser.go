// Package browser is the frontend adapter's abstraction over
// whatever thing is driving Chrome. There are two production
// implementations — a real one built on go-rod, and a no-op fake
// tests use to exercise the adapter's control-flow without
// spinning a real Chromium.
//
// Only the adapter's actual needs live on this interface; every
// added method is a new burden on the fake.
package browser

import "context"

// Browser is the minimum surface the frontend adapter needs to
// drive a browser session over CDP.
type Browser interface {
	Launch(ctx context.Context) error

	Navigate(ctx context.Context, url string) error

	Close(ctx context.Context) error

	EnableDebugger(ctx context.Context) error

	SetBreakpointByURL(ctx context.Context, spec BreakpointSpec) (BreakpointHandle, error)

	RemoveBreakpoint(ctx context.Context, id string) error
}

// BreakpointSpec captures everything CDP's Debugger.setBreakpointByUrl
// needs to place a breakpoint. URLRegex matches the generated
// script URL (source-map's file field, escaped) — cheaper than
// listening to Debugger.scriptParsed and works even if the
// script has not been loaded yet.
type BreakpointSpec struct {
	URLRegex string

	LineNumber int

	ColumnNumber int

	Condition string
}

// BreakpointHandle is what SetBreakpointByURL returns — the CDP
// id we later hand to RemoveBreakpoint, plus every actual
// location Chrome resolved the pattern to. Locations is empty
// when no matching script has parsed yet; the breakpoint is
// still registered and fires as soon as one does.
type BreakpointHandle struct {
	ID string

	Locations []BreakpointLocation
}

// BreakpointLocation is one script line/column at which a
// breakpoint physically resides.
type BreakpointLocation struct {
	ScriptURL string

	LineNumber int

	ColumnNumber int
}

// Options configures a real browser launch. Zero values are
// safe: Headless defaults to true, and the launcher picks a
// binary via the standard PATH search.
type Options struct {
	Headless bool

	BinaryPath string

	ExtraArgs []string
}
