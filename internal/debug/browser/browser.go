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

	OnPaused(fn PausedHandler)

	OnResumed(fn ResumedHandler)

	Resume(ctx context.Context) error

	Pause(ctx context.Context) error

	StepOver(ctx context.Context) error

	StepInto(ctx context.Context) error

	StepOut(ctx context.Context) error

	GetProperties(ctx context.Context, objectID string) ([]CDPProperty, error)

	EvaluateOnCallFrame(ctx context.Context, callFrameID, expression string) (*CDPRemoteObject, error)

	EvaluateGlobal(ctx context.Context, expression string) (*CDPRemoteObject, error)

	AddBinding(ctx context.Context, name string) error

	OnBindingCalled(fn BindingCalledHandler)
}

// BindingCalledHandler is invoked every time the browser fires
// a Runtime.bindingCalled event for a binding Sova has
// registered via AddBinding. Payload is the string the JS side
// passed to the binding function.
type BindingCalledHandler func(ctx context.Context, name string, payload string)

// PausedHandler is invoked once for every Debugger.paused CDP
// event Chrome fires. The adapter uses it to translate JS frames
// back to Sova, cache them, and push a DAP stopped event to the
// IDE.
type PausedHandler func(ctx context.Context, ev PausedEvent)

// ResumedHandler is invoked once when Chrome resumes on its own
// (e.g. user hits Continue in DevTools while our adapter is also
// attached). Not fired for adapter-initiated Resume — callers can
// safely tear down paused-state in their own Resume flow.
type ResumedHandler func(ctx context.Context)

// PausedEvent is Sova's Browser-layer representation of one CDP
// Debugger.paused notification. Only fields the adapter needs
// live here — richer state (async stacks, scope object IDs) can
// be added later without touching the adapter's mainline.
type PausedEvent struct {
	Reason string

	HitBreakpointIDs []string

	CallFrames []CDPFrame
}

// CDPFrame is one JS call frame as CDP reports it. LineNumber
// and ColumnNumber are 0-based (CDP convention).
type CDPFrame struct {
	CallFrameID string

	FunctionName string

	URL string

	LineNumber int

	ColumnNumber int

	ScopeChain []CDPScope

	This *CDPRemoteObject
}

// CDPScope is one scope entry inside a CallFrame.ScopeChain.
// Type is one of 'global', 'local', 'with', 'closure',
// 'catch', 'block', 'script', 'eval', 'module',
// 'wasm-expression-stack'. ObjectID references the CDP
// RemoteObject holding the scope's bindings.
type CDPScope struct {
	Type string

	Name string

	ObjectID string
}

// CDPRemoteObject is Sova's Browser-layer view of one CDP
// Runtime.RemoteObject. Only fields the adapter actually looks
// at survive here — CDP has ~15 more we deliberately drop.
type CDPRemoteObject struct {
	Type string

	Subtype string

	ClassName string

	ObjectID string

	Description string

	Value []byte
}

// CDPProperty is one property returned by Runtime.getProperties.
type CDPProperty struct {
	Name string

	Value *CDPRemoteObject

	Writable bool

	Enumerable bool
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
