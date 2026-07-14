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
}

// Options configures a real browser launch. Zero values are
// safe: Headless defaults to true, and the launcher picks a
// binary via the standard PATH search.
type Options struct {
	Headless bool

	BinaryPath string

	ExtraArgs []string
}
