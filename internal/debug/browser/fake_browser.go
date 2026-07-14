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

// Close records the call and returns CloseErr.
func (f *Fake) Close(ctx context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.Events = append(f.Events, "close")
	f.launched = false
	return f.CloseErr
}
