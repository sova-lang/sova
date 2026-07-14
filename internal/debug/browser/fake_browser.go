package browser

import (
	"context"
	"errors"
	"fmt"
	"sync"
)

// NewFake returns an in-memory Browser used by tests. It records
// calls in the order they arrive; the test asserts against
// Fake.Events after driving the adapter.
func NewFake() *Fake {
	return &Fake{}
}

// Fake is the test-only Browser. Every call appends a string to
// Events; explicit failure hooks let a test simulate a launch or
// navigate error without a real browser.
type Fake struct {
	mu     sync.Mutex
	Events []string

	LaunchErr             error
	NavigateErr           error
	CloseErr              error
	EnableDebuggerErr     error
	SetBreakpointErr      error
	RemoveBreakpointErr   error

	Breakpoints []BreakpointSpec

	launched  bool
	nextBPID  int

	pausedFn  PausedHandler
	resumedFn ResumedHandler

	ResumeErr   error
	PauseErr    error
	StepOverErr error
	StepIntoErr error
	StepOutErr  error

	Properties map[string][]CDPProperty

	GetPropertiesErr error

	Evaluations map[string]*CDPRemoteObject
	EvaluatedExprs []string
	EvaluateErr    error

	GlobalEvaluations map[string]*CDPRemoteObject
	GlobalEvaluatedExprs []string
	EvaluateGlobalErr    error
	EvaluateGlobalOverride func(expr string) *CDPRemoteObject

	AddedBindings []string
	AddBindingErr error

	bindingFn BindingCalledHandler
}

// Launch records the call and returns LaunchErr. Double-launch
// is rejected to mirror the real Browser.
func (f *Fake) Launch(ctx context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	if f.launched {
		return errors.New("browser: already launched")
	}

	f.Events = append(f.Events, "launch")
	if f.LaunchErr != nil {
		return f.LaunchErr
	}

	f.launched = true
	return nil
}

// Navigate records the destination URL alongside the call.
func (f *Fake) Navigate(ctx context.Context, url string) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.Events = append(f.Events, "navigate:"+url)
	return f.NavigateErr
}

// EnableDebugger records the call and returns EnableDebuggerErr.
func (f *Fake) EnableDebugger(ctx context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.Events = append(f.Events, "enableDebugger")
	return f.EnableDebuggerErr
}

// SetBreakpointByURL records the spec, invents a synthetic ID,
// and echoes the requested position back as the sole location so
// verified-breakpoint assertions can see something.
func (f *Fake) SetBreakpointByURL(ctx context.Context, spec BreakpointSpec) (BreakpointHandle, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.Events = append(f.Events, fmt.Sprintf("setBP:%s:%d:%d", spec.URLRegex, spec.LineNumber, spec.ColumnNumber))
	f.Breakpoints = append(f.Breakpoints, spec)
	if f.SetBreakpointErr != nil {
		return BreakpointHandle{}, f.SetBreakpointErr
	}

	f.nextBPID++

	return BreakpointHandle{
		ID: fmt.Sprintf("bp-%d", f.nextBPID),
		Locations: []BreakpointLocation{{
			LineNumber:   spec.LineNumber,
			ColumnNumber: spec.ColumnNumber,
		}},
	}, nil
}

// RemoveBreakpoint records the id and returns RemoveBreakpointErr.
func (f *Fake) RemoveBreakpoint(ctx context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.Events = append(f.Events, "removeBP:"+id)
	return f.RemoveBreakpointErr
}

// OnPaused stores the adapter's paused callback so tests can
// synthesize a CDP paused event via TriggerPaused.
func (f *Fake) OnPaused(fn PausedHandler) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.pausedFn = fn
}

// OnResumed stores the adapter's resume callback.
func (f *Fake) OnResumed(fn ResumedHandler) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.resumedFn = fn
}

// Resume records the call and returns ResumeErr.
func (f *Fake) Resume(ctx context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.Events = append(f.Events, "resume")
	return f.ResumeErr
}

// Pause records the call and returns PauseErr.
func (f *Fake) Pause(ctx context.Context) error {
	return f.recordSimple("pause", f.PauseErr)
}

// StepOver records the call and returns StepOverErr.
func (f *Fake) StepOver(ctx context.Context) error {
	return f.recordSimple("stepOver", f.StepOverErr)
}

// StepInto records the call and returns StepIntoErr.
func (f *Fake) StepInto(ctx context.Context) error {
	return f.recordSimple("stepInto", f.StepIntoErr)
}

// StepOut records the call and returns StepOutErr.
func (f *Fake) StepOut(ctx context.Context) error {
	return f.recordSimple("stepOut", f.StepOutErr)
}

func (f *Fake) recordSimple(event string, err error) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.Events = append(f.Events, event)
	return err
}

// TriggerPaused invokes the registered paused handler
// synchronously, letting tests drive the adapter's
// stopped-event pipeline without a real browser.
func (f *Fake) TriggerPaused(ctx context.Context, ev PausedEvent) {
	f.mu.Lock()
	fn := f.pausedFn
	f.mu.Unlock()

	if fn != nil {
		fn(ctx, ev)
	}
}

// TriggerResumed invokes the registered resumed handler
// synchronously.
func (f *Fake) TriggerResumed(ctx context.Context) {
	f.mu.Lock()
	fn := f.resumedFn
	f.mu.Unlock()

	if fn != nil {
		fn(ctx)
	}
}

// GetProperties returns the props stashed for objectID in
// Fake.Properties, or a hard-coded empty slice when unset. Real
// tests populate Properties directly with the shape they want
// to see.
func (f *Fake) GetProperties(ctx context.Context, objectID string) ([]CDPProperty, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.Events = append(f.Events, "getProperties:"+objectID)
	if f.GetPropertiesErr != nil {
		return nil, f.GetPropertiesErr
	}

	if props, ok := f.Properties[objectID]; ok {
		return props, nil
	}

	return []CDPProperty{}, nil
}

// EvaluateOnCallFrame records the expression, records the
// call, and returns Evaluations[expression] when the test
// pre-seeded a canned response. Otherwise returns a stub with
// Description = "<no eval>".
func (f *Fake) EvaluateOnCallFrame(ctx context.Context, callFrameID, expression string) (*CDPRemoteObject, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.Events = append(f.Events, "eval:"+callFrameID+":"+expression)
	f.EvaluatedExprs = append(f.EvaluatedExprs, expression)
	if f.EvaluateErr != nil {
		return nil, f.EvaluateErr
	}

	if ro, ok := f.Evaluations[expression]; ok {
		return ro, nil
	}

	return &CDPRemoteObject{Type: "undefined", Description: "<no eval>"}, nil
}

// EvaluateGlobal records the expression, records the call,
// returns GlobalEvaluations[expression] when the test
// pre-seeded a canned response.
func (f *Fake) EvaluateGlobal(ctx context.Context, expression string) (*CDPRemoteObject, error) {
	f.mu.Lock()
	override := f.EvaluateGlobalOverride
	err := f.EvaluateGlobalErr

	f.Events = append(f.Events, "evalGlobal:"+expression)
	f.GlobalEvaluatedExprs = append(f.GlobalEvaluatedExprs, expression)

	canned, ok := f.GlobalEvaluations[expression]
	f.mu.Unlock()

	if err != nil {
		return nil, err
	}

	if override != nil {
		if ro := override(expression); ro != nil {
			return ro, nil
		}
	}

	if ok {
		return canned, nil
	}

	return &CDPRemoteObject{Type: "undefined"}, nil
}

// AddBinding records the name and returns AddBindingErr.
func (f *Fake) AddBinding(ctx context.Context, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.Events = append(f.Events, "addBinding:"+name)
	f.AddedBindings = append(f.AddedBindings, name)
	return f.AddBindingErr
}

// OnBindingCalled stores the callback.
func (f *Fake) OnBindingCalled(fn BindingCalledHandler) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.bindingFn = fn
}

// TriggerBindingCalled invokes the registered binding
// handler synchronously so tests can simulate a JS-side call
// to a bound function.
func (f *Fake) TriggerBindingCalled(ctx context.Context, name, payload string) {
	f.mu.Lock()
	fn := f.bindingFn
	f.mu.Unlock()

	if fn != nil {
		fn(ctx, name, payload)
	}
}

// Close records the call and returns CloseErr.
func (f *Fake) Close(ctx context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.Events = append(f.Events, "close")
	f.launched = false
	return f.CloseErr
}
