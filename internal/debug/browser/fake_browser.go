package browser

import (
	"context"
	"errors"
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

	LaunchErr   error
	NavigateErr error
	CloseErr    error

	launched bool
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

// Close records the call and returns CloseErr.
func (f *Fake) Close(ctx context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.Events = append(f.Events, "close")
	f.launched = false
	return f.CloseErr
}
