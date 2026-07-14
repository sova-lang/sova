// Package dap implements the tiny slice of the Debug Adapter
// Protocol Sova needs to bridge between an IDE (VS Code, Neovim,
// JetBrains) and a target-side debug backend (CDP for the
// frontend, Delve for the backend). The full spec is enormous;
// only the message shapes we actually emit or handle live here.
//
// The types are hand-authored rather than generated so we can
// keep them tight — most DAP fields Sova doesn't emit are simply
// absent from the struct instead of nil-tagged.
package dap

import "encoding/json"

// Message is the common envelope every DAP wire object shares.
// Requests, responses, and events extend it with Type-specific
// fields.
type Message struct {
	Seq  int    `json:"seq"`
	Type string `json:"type"`
}

// Request is a DAP request received from the IDE. Arguments is
// left as raw JSON so command-specific handlers can decode into
// their own argument struct without going through an any-typed
// intermediate.
type Request struct {
	Message
	Command   string          `json:"command"`
	Arguments json.RawMessage `json:"arguments,omitempty"`
}

// Response is a DAP response sent from the adapter to the IDE.
// A single Response type covers both success and failure — set
// Success=false and populate Message on failure paths.
type Response struct {
	Seq        int    `json:"seq"`
	Type       string `json:"type"`
	RequestSeq int    `json:"request_seq"`
	Success    bool   `json:"success"`
	Command    string `json:"command"`
	Message    string `json:"message,omitempty"`
	Body       any    `json:"body,omitempty"`
}

// Event is a DAP event pushed from the adapter to the IDE
// without a corresponding request — 'initialized', 'stopped',
// 'output', 'terminated', and so on.
type Event struct {
	Message
	Event string `json:"event"`
	Body  any    `json:"body,omitempty"`
}

// InitializeArguments carries the IDE's client capabilities on
// the initialize request. Sova only cares about a subset —
// pathFormat and locale in particular — but we accept the full
// struct so future capability negotiation stays cheap.
type InitializeArguments struct {
	ClientID                     string `json:"clientID,omitempty"`
	ClientName                   string `json:"clientName,omitempty"`
	AdapterID                    string `json:"adapterID,omitempty"`
	Locale                       string `json:"locale,omitempty"`
	LinesStartAt1                *bool  `json:"linesStartAt1,omitempty"`
	ColumnsStartAt1              *bool  `json:"columnsStartAt1,omitempty"`
	PathFormat                   string `json:"pathFormat,omitempty"`
	SupportsVariableType         bool   `json:"supportsVariableType,omitempty"`
	SupportsRunInTerminalRequest bool   `json:"supportsRunInTerminalRequest,omitempty"`
}

// Capabilities is the adapter's advertised feature set, sent
// back in the initialize response body. Booleans left off are
// treated as false by the IDE.
type Capabilities struct {
	SupportsConfigurationDoneRequest bool `json:"supportsConfigurationDoneRequest,omitempty"`
	SupportsConditionalBreakpoints   bool `json:"supportsConditionalBreakpoints,omitempty"`
	SupportsHitConditionalBreakpoints bool `json:"supportsHitConditionalBreakpoints,omitempty"`
	SupportsFunctionBreakpoints      bool `json:"supportsFunctionBreakpoints,omitempty"`
	SupportsEvaluateForHovers        bool `json:"supportsEvaluateForHovers,omitempty"`
	SupportsStepBack                 bool `json:"supportsStepBack,omitempty"`
	SupportsSetVariable              bool `json:"supportsSetVariable,omitempty"`
	SupportsRestartFrame             bool `json:"supportsRestartFrame,omitempty"`
	SupportsGotoTargetsRequest       bool `json:"supportsGotoTargetsRequest,omitempty"`
	SupportsStepInTargetsRequest     bool `json:"supportsStepInTargetsRequest,omitempty"`
	SupportsCompletionsRequest       bool `json:"supportsCompletionsRequest,omitempty"`
	SupportsExceptionInfoRequest     bool `json:"supportsExceptionInfoRequest,omitempty"`
	SupportsTerminateRequest         bool `json:"supportsTerminateRequest,omitempty"`
	SupportsDisassembleRequest       bool `json:"supportsDisassembleRequest,omitempty"`
	SupportsLogPoints                bool `json:"supportsLogPoints,omitempty"`
	SupportsCancelRequest            bool `json:"supportsCancelRequest,omitempty"`
	SupportTerminateDebuggee         bool `json:"supportTerminateDebuggee,omitempty"`
	SupportsClipboardContext         bool `json:"supportsClipboardContext,omitempty"`
}

// LaunchArguments is Sova's shape for the launch request. The
// DAP spec leaves launch arguments adapter-defined; these are
// the fields the sova frontend adapter honours.
type LaunchArguments struct {
	NoDebug  bool   `json:"noDebug,omitempty"`
	URL      string `json:"url,omitempty"`
	Headless *bool  `json:"headless,omitempty"`
	Cwd      string `json:"cwd,omitempty"`
	ProjectRoot string `json:"projectRoot,omitempty"`
	SourceMap  string `json:"sourceMap,omitempty"`
	Sidecar    string `json:"sidecar,omitempty"`
}

// Thread is a DAP thread as returned from the threads request.
// The frontend adapter presents Chrome as a single synthetic
// thread; multi-thread targets set the id per goroutine or
// worker.
type Thread struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

// ThreadsResponseBody is the body of a threads response.
type ThreadsResponseBody struct {
	Threads []Thread `json:"threads"`
}

// TerminatedEventBody is the body of a terminated event. Sova
// never sets Restart — we always terminate for real.
type TerminatedEventBody struct {
	Restart bool `json:"restart,omitempty"`
}

// OutputEventBody is the body of an output event, used to pipe
// diagnostic messages back to the IDE's debug console.
type OutputEventBody struct {
	Category string `json:"category,omitempty"`
	Output   string `json:"output"`
}

// Source names a file the IDE thinks of as debuggable — most
// often an absolute path on the developer's machine.
type Source struct {
	Name string `json:"name,omitempty"`

	Path string `json:"path,omitempty"`

	SourceReference int `json:"sourceReference,omitempty"`
}

// SourceBreakpoint is one desired breakpoint on the setBreakpoints
// request. Column is 1-based when the client set columnsStartAt1
// (Sova always assumes that — matches VS Code's default).
type SourceBreakpoint struct {
	Line int `json:"line"`

	Column int `json:"column,omitempty"`

	Condition string `json:"condition,omitempty"`

	HitCondition string `json:"hitCondition,omitempty"`

	LogMessage string `json:"logMessage,omitempty"`
}

// SetBreakpointsArguments is the argument shape for the
// setBreakpoints request.
type SetBreakpointsArguments struct {
	Source Source `json:"source"`

	Breakpoints []SourceBreakpoint `json:"breakpoints,omitempty"`

	Lines []int `json:"lines,omitempty"`

	SourceModified bool `json:"sourceModified,omitempty"`
}

// Breakpoint is what the adapter reports back — one entry per
// requested breakpoint, verified true only when the mapping and
// the CDP call both succeeded.
type Breakpoint struct {
	ID int `json:"id,omitempty"`

	Verified bool `json:"verified"`

	Message string `json:"message,omitempty"`

	Source *Source `json:"source,omitempty"`

	Line int `json:"line,omitempty"`

	Column int `json:"column,omitempty"`

	EndLine int `json:"endLine,omitempty"`

	EndColumn int `json:"endColumn,omitempty"`
}

// SetBreakpointsResponseBody wraps the breakpoint list.
type SetBreakpointsResponseBody struct {
	Breakpoints []Breakpoint `json:"breakpoints"`
}

// StoppedEventBody is the body of a stopped event. Reason is
// one of the DAP-defined values ('breakpoint', 'step',
// 'exception', 'pause', 'entry', ...), or an adapter-specific
// string if none of the above fits.
type StoppedEventBody struct {
	Reason string `json:"reason"`

	Description string `json:"description,omitempty"`

	ThreadID int `json:"threadId"`

	PreserveFocusHint bool `json:"preserveFocusHint,omitempty"`

	Text string `json:"text,omitempty"`

	AllThreadsStopped bool `json:"allThreadsStopped,omitempty"`

	HitBreakpointIDs []int `json:"hitBreakpointIds,omitempty"`
}

// ContinuedEventBody is the body of a continued event.
type ContinuedEventBody struct {
	ThreadID int `json:"threadId"`

	AllThreadsContinued bool `json:"allThreadsContinued,omitempty"`
}

// StackTraceArguments is the request body for stackTrace.
type StackTraceArguments struct {
	ThreadID int `json:"threadId"`

	StartFrame int `json:"startFrame,omitempty"`

	Levels int `json:"levels,omitempty"`
}

// StackFrame is one entry in the stack-trace response.
type StackFrame struct {
	ID int `json:"id"`

	Name string `json:"name"`

	Source *Source `json:"source,omitempty"`

	Line int `json:"line"`

	Column int `json:"column"`

	EndLine int `json:"endLine,omitempty"`

	EndColumn int `json:"endColumn,omitempty"`

	PresentationHint string `json:"presentationHint,omitempty"`
}

// StackTraceResponseBody wraps the frames slice + the total
// frame count (which lets the IDE render 'showing 20 of 47').
type StackTraceResponseBody struct {
	StackFrames []StackFrame `json:"stackFrames"`

	TotalFrames int `json:"totalFrames,omitempty"`
}

// ContinueArguments is the request body for continue.
type ContinueArguments struct {
	ThreadID int `json:"threadId"`

	SingleThread bool `json:"singleThread,omitempty"`
}

// ContinueResponseBody is the response body for continue.
type ContinueResponseBody struct {
	AllThreadsContinued bool `json:"allThreadsContinued,omitempty"`
}

// ScopesArguments is the request body for scopes.
type ScopesArguments struct {
	FrameID int `json:"frameId"`
}

// Scope is one entry in the scopes response.
type Scope struct {
	Name string `json:"name"`

	PresentationHint string `json:"presentationHint,omitempty"`

	VariablesReference int `json:"variablesReference"`

	NamedVariables int `json:"namedVariables,omitempty"`

	IndexedVariables int `json:"indexedVariables,omitempty"`

	Expensive bool `json:"expensive"`

	Source *Source `json:"source,omitempty"`
}

// ScopesResponseBody wraps the scope list.
type ScopesResponseBody struct {
	Scopes []Scope `json:"scopes"`
}

// VariablesArguments is the request body for variables.
type VariablesArguments struct {
	VariablesReference int `json:"variablesReference"`

	Filter string `json:"filter,omitempty"`

	Start int `json:"start,omitempty"`

	Count int `json:"count,omitempty"`
}

// Variable is one entry in the variables response.
type Variable struct {
	Name string `json:"name"`

	Value string `json:"value"`

	Type string `json:"type,omitempty"`

	VariablesReference int `json:"variablesReference"`

	NamedVariables int `json:"namedVariables,omitempty"`

	IndexedVariables int `json:"indexedVariables,omitempty"`

	EvaluateName string `json:"evaluateName,omitempty"`
}

// VariablesResponseBody wraps the variable list.
type VariablesResponseBody struct {
	Variables []Variable `json:"variables"`
}

// EvaluateArguments is the request body for evaluate. Context
// is one of 'watch', 'hover', 'repl', 'clipboard', or an
// adapter-specific string.
type EvaluateArguments struct {
	Expression string `json:"expression"`

	FrameID int `json:"frameId,omitempty"`

	Context string `json:"context,omitempty"`
}

// EvaluateResponseBody is the response body for evaluate.
type EvaluateResponseBody struct {
	Result string `json:"result"`

	Type string `json:"type,omitempty"`

	VariablesReference int `json:"variablesReference"`

	NamedVariables int `json:"namedVariables,omitempty"`

	IndexedVariables int `json:"indexedVariables,omitempty"`
}
