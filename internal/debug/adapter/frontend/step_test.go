package frontend

import (
	"context"
	"io"
	"testing"
	"time"

	"sova/internal/debug/browser"
)

func TestStepCommandsRouteToCDP(t *testing.T) {
	cases := []struct {
		name, dapCmd, wantEvent string
	}{
		{"next -> stepOver", "next", "stepOver"},
		{"stepIn -> stepInto", "stepIn", "stepInto"},
		{"stepOut -> stepOut", "stepOut", "stepOut"},
		{"pause -> pause", "pause", "pause"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fake := browser.NewFake()

			adapterOut := &syncBuffer{}
			pr, pw := io.Pipe()
			client := newTestClient(pw, adapterOut)

			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			done := make(chan error, 1)
			go func() {
				done <- Run(ctx, Options{Reader: pr, Writer: adapterOut, Browser: fake})
			}()

			client.request(t, "initialize", nil)
			client.awaitEvent(t, "initialized")
			client.request(t, "launch", map[string]any{"url": "http://x"})

			resp := client.request(t, tc.dapCmd, map[string]any{"threadId": 1})
			if !resp.Success {
				t.Fatalf("%s failed: %s", tc.dapCmd, resp.Message)
			}

			sawIt := false
			for _, ev := range fake.Events {
				if ev == tc.wantEvent {
					sawIt = true
					break
				}
			}

			if !sawIt {
				t.Errorf("%s did not call CDP %s; events=%v", tc.dapCmd, tc.wantEvent, fake.Events)
			}

			client.request(t, "disconnect", nil)
			client.awaitEvent(t, "terminated")
			pw.Close()
			<-done
		})
	}
}

func TestStepBeforeLaunchFails(t *testing.T) {
	fake := browser.NewFake()

	adapterOut := &syncBuffer{}
	pr, pw := io.Pipe()
	client := newTestClient(pw, adapterOut)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, Options{Reader: pr, Writer: adapterOut, Browser: fake})
	}()

	client.request(t, "initialize", nil)
	client.awaitEvent(t, "initialized")

	resp := client.request(t, "next", map[string]any{"threadId": 1})
	if resp.Success {
		t.Fatal("next before launch should fail")
	}

	client.request(t, "disconnect", nil)
	client.awaitEvent(t, "terminated")
	pw.Close()
	<-done
}
