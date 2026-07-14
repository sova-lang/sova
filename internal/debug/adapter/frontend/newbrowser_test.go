package frontend

import (
	"context"
	"io"
	"sync/atomic"
	"testing"
	"time"

	"sova/internal/debug/browser"
)

func TestNewBrowserReceivesHeadlessFromLaunchArgs(t *testing.T) {
	cases := []struct {
		name          string
		headlessArg   any
		wantHeadless  bool
	}{
		{"omitted -> default headless true", nil, true},
		{"true", true, true},
		{"false", false, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var (
				gotHeadless atomic.Bool
				called      atomic.Int32
			)

			fake := browser.NewFake()

			adapterOut := &syncBuffer{}
			pr, pw := io.Pipe()
			client := newTestClient(pw, adapterOut)

			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			done := make(chan error, 1)
			go func() {
				done <- Run(ctx, Options{
					Reader: pr,
					Writer: adapterOut,
					NewBrowser: func(headless bool) browser.Browser {
						called.Add(1)
						gotHeadless.Store(headless)
						return fake
					},
				})
			}()

			client.request(t, "initialize", nil)
			client.awaitEvent(t, "initialized")

			launchArgs := map[string]any{"url": "http://localhost:1234"}
			if tc.headlessArg != nil {
				launchArgs["headless"] = tc.headlessArg
			}

			resp := client.request(t, "launch", launchArgs)
			if !resp.Success {
				t.Fatalf("launch failed: %s", resp.Message)
			}

			if called.Load() != 1 {
				t.Errorf("NewBrowser call count = %d, want 1", called.Load())
			}

			if gotHeadless.Load() != tc.wantHeadless {
				t.Errorf("NewBrowser headless arg = %v, want %v", gotHeadless.Load(), tc.wantHeadless)
			}

			client.request(t, "disconnect", nil)
			client.awaitEvent(t, "terminated")
			pw.Close()
			<-done
		})
	}
}

func TestRunRejectsMissingBrowserAndFactory(t *testing.T) {
	pr, pw := io.Pipe()
	defer pw.Close()

	err := Run(context.Background(), Options{Reader: pr, Writer: &syncBuffer{}})
	if err == nil {
		t.Fatal("expected error when neither Browser nor NewBrowser is set")
	}
}
