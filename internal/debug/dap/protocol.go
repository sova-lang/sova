package dap

import "encoding/json"

type Message struct {
	Seq  int    `json:"seq"`
	Type string `json:"type"`
}

type Request struct {
	Message
	Command   string          `json:"command"`
	Arguments json.RawMessage `json:"arguments,omitempty"`
}

type Response struct {
	Seq        int    `json:"seq"`
	Type       string `json:"type"`
	RequestSeq int    `json:"request_seq"`
	Success    bool   `json:"success"`
	Command    string `json:"command"`
	Message    string `json:"message,omitempty"`
	Body       any    `json:"body,omitempty"`
}

type Event struct {
	Message
	Event string `json:"event"`
	Body  any    `json:"body,omitempty"`
}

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

type Capabilities struct {
	SupportsConfigurationDoneRequest  bool `json:"supportsConfigurationDoneRequest,omitempty"`
	SupportsConditionalBreakpoints    bool `json:"supportsConditionalBreakpoints,omitempty"`
	SupportsHitConditionalBreakpoints bool `json:"supportsHitConditionalBreakpoints,omitempty"`
	SupportsFunctionBreakpoints       bool `json:"supportsFunctionBreakpoints,omitempty"`
	SupportsEvaluateForHovers         bool `json:"supportsEvaluateForHovers,omitempty"`
	SupportsStepBack                  bool `json:"supportsStepBack,omitempty"`
	SupportsSetVariable               bool `json:"supportsSetVariable,omitempty"`
	SupportsRestartFrame              bool `json:"supportsRestartFrame,omitempty"`
	SupportsGotoTargetsRequest        bool `json:"supportsGotoTargetsRequest,omitempty"`
	SupportsStepInTargetsRequest      bool `json:"supportsStepInTargetsRequest,omitempty"`
	SupportsCompletionsRequest        bool `json:"supportsCompletionsRequest,omitempty"`
	SupportsExceptionInfoRequest      bool `json:"supportsExceptionInfoRequest,omitempty"`
	SupportsTerminateRequest          bool `json:"supportsTerminateRequest,omitempty"`
	SupportsDisassembleRequest        bool `json:"supportsDisassembleRequest,omitempty"`
	SupportsLogPoints                 bool `json:"supportsLogPoints,omitempty"`
	SupportsCancelRequest             bool `json:"supportsCancelRequest,omitempty"`
	SupportTerminateDebuggee          bool `json:"supportTerminateDebuggee,omitempty"`
	SupportsClipboardContext          bool `json:"supportsClipboardContext,omitempty"`
}

type LaunchArguments struct {
	NoDebug     bool   `json:"noDebug,omitempty"`
	URL         string `json:"url,omitempty"`
	Headless    *bool  `json:"headless,omitempty"`
	Cwd         string `json:"cwd,omitempty"`
	ProjectRoot string `json:"projectRoot,omitempty"`
	SourceMap   string `json:"sourceMap,omitempty"`
	Sidecar     string `json:"sidecar,omitempty"`
}

type Thread struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

type ThreadsResponseBody struct {
	Threads []Thread `json:"threads"`
}

type TerminatedEventBody struct {
	Restart bool `json:"restart,omitempty"`
}

type OutputEventBody struct {
	Category string `json:"category,omitempty"`
	Output   string `json:"output"`
}

type Source struct {
	Name string `json:"name,omitempty"`

	Path string `json:"path,omitempty"`

	SourceReference int `json:"sourceReference,omitempty"`
}

type SourceBreakpoint struct {
	Line int `json:"line"`

	Column int `json:"column,omitempty"`

	Condition string `json:"condition,omitempty"`

	HitCondition string `json:"hitCondition,omitempty"`

	LogMessage string `json:"logMessage,omitempty"`
}

type SetBreakpointsArguments struct {
	Source Source `json:"source"`

	Breakpoints []SourceBreakpoint `json:"breakpoints,omitempty"`

	Lines []int `json:"lines,omitempty"`

	SourceModified bool `json:"sourceModified,omitempty"`
}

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

type SetBreakpointsResponseBody struct {
	Breakpoints []Breakpoint `json:"breakpoints"`
}

type StoppedEventBody struct {
	Reason string `json:"reason"`

	Description string `json:"description,omitempty"`

	ThreadID int `json:"threadId"`

	PreserveFocusHint bool `json:"preserveFocusHint,omitempty"`

	Text string `json:"text,omitempty"`

	AllThreadsStopped bool `json:"allThreadsStopped,omitempty"`

	HitBreakpointIDs []int `json:"hitBreakpointIds,omitempty"`
}

type ContinuedEventBody struct {
	ThreadID int `json:"threadId"`

	AllThreadsContinued bool `json:"allThreadsContinued,omitempty"`
}

type StackTraceArguments struct {
	ThreadID int `json:"threadId"`

	StartFrame int `json:"startFrame,omitempty"`

	Levels int `json:"levels,omitempty"`
}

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

type StackTraceResponseBody struct {
	StackFrames []StackFrame `json:"stackFrames"`

	TotalFrames int `json:"totalFrames,omitempty"`
}

type ContinueArguments struct {
	ThreadID int `json:"threadId"`

	SingleThread bool `json:"singleThread,omitempty"`
}

type ContinueResponseBody struct {
	AllThreadsContinued bool `json:"allThreadsContinued,omitempty"`
}

type ScopesArguments struct {
	FrameID int `json:"frameId"`
}

type Scope struct {
	Name string `json:"name"`

	PresentationHint string `json:"presentationHint,omitempty"`

	VariablesReference int `json:"variablesReference"`

	NamedVariables int `json:"namedVariables,omitempty"`

	IndexedVariables int `json:"indexedVariables,omitempty"`

	Expensive bool `json:"expensive"`

	Source *Source `json:"source,omitempty"`
}

type ScopesResponseBody struct {
	Scopes []Scope `json:"scopes"`
}

type VariablesArguments struct {
	VariablesReference int `json:"variablesReference"`

	Filter string `json:"filter,omitempty"`

	Start int `json:"start,omitempty"`

	Count int `json:"count,omitempty"`
}

type Variable struct {
	Name string `json:"name"`

	Value string `json:"value"`

	Type string `json:"type,omitempty"`

	VariablesReference int `json:"variablesReference"`

	NamedVariables int `json:"namedVariables,omitempty"`

	IndexedVariables int `json:"indexedVariables,omitempty"`

	EvaluateName string `json:"evaluateName,omitempty"`
}

type VariablesResponseBody struct {
	Variables []Variable `json:"variables"`
}

type EvaluateArguments struct {
	Expression string `json:"expression"`

	FrameID int `json:"frameId,omitempty"`

	Context string `json:"context,omitempty"`
}

type EvaluateResponseBody struct {
	Result string `json:"result"`

	Type string `json:"type,omitempty"`

	VariablesReference int `json:"variablesReference"`

	NamedVariables int `json:"namedVariables,omitempty"`

	IndexedVariables int `json:"indexedVariables,omitempty"`
}
