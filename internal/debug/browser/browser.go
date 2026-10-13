package browser

import "context"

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

type BindingCalledHandler func(ctx context.Context, name string, payload string)

type PausedHandler func(ctx context.Context, ev PausedEvent)

type ResumedHandler func(ctx context.Context)

type PausedEvent struct {
	Reason string

	HitBreakpointIDs []string

	CallFrames []CDPFrame
}

type CDPFrame struct {
	CallFrameID string

	FunctionName string

	URL string

	LineNumber int

	ColumnNumber int

	ScopeChain []CDPScope

	This *CDPRemoteObject
}

type CDPScope struct {
	Type string

	Name string

	ObjectID string
}

type CDPRemoteObject struct {
	Type string

	Subtype string

	ClassName string

	ObjectID string

	Description string

	Value []byte
}

type CDPProperty struct {
	Name string

	Value *CDPRemoteObject

	Writable bool

	Enumerable bool
}

type BreakpointSpec struct {
	URLRegex string

	LineNumber int

	ColumnNumber int

	Condition string
}

type BreakpointHandle struct {
	ID string

	Locations []BreakpointLocation
}

type BreakpointLocation struct {
	ScriptURL string

	LineNumber int

	ColumnNumber int
}

type Options struct {
	Headless bool

	BinaryPath string

	ExtraArgs []string
}
