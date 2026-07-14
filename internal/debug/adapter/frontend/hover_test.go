package frontend

import (
	"context"
	"io"
	"testing"
	"time"

	"sova/internal/debug/browser"
	"sova/internal/debug/dap"
)

func TestInitializeAdvertisesHoverSupport(t *testing.T) {
	fake := browser.NewFake()

	adapterOut := &syncBuffer{}

	pr, pw := io.Pipe()
	client := newTestClient(pw, adapterOut)

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, Options{Reader: pr, Writer: adapterOut, Browser: fake})
	}()

	resp := client.request(t, "initialize", nil)

	var caps dap.Capabilities
	decodeBody(t, resp.Body, &caps)
	if !caps.SupportsEvaluateForHovers {
		t.Error("SupportsEvaluateForHovers = false; want true so VS Code fires hover-evaluate")
	}

	if !caps.SupportsConditionalBreakpoints {
		t.Error("SupportsConditionalBreakpoints = false; want true (setBreakpoints passes condition through)")
	}

	if !caps.SupportsClipboardContext {
		t.Error("SupportsClipboardContext = false; want true (evaluate accepts context='clipboard')")
	}

	client.request(t, "disconnect", nil)
	client.awaitEvent(t, "terminated")
	pw.Close()
	<-done
}

func TestEvaluateHoverContextSilentOnFailure(t *testing.T) {
	fake := browser.NewFake()

	adapterOut := &syncBuffer{}

	pr, pw := io.Pipe()
	client := newTestClient(pw, adapterOut)

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, Options{Reader: pr, Writer: adapterOut, Browser: fake})
	}()

	client.request(t, "initialize", nil)
	client.awaitEvent(t, "initialized")
	client.request(t, "launch", map[string]any{"url": "http://x"})

	resp := client.request(t, "evaluate", map[string]any{
		"expression": "someIdent",
		"context":    "hover",
	})

	if !resp.Success {
		t.Errorf("hover evaluate should succeed silently even without paused frame; got Success=false msg=%q", resp.Message)
	}

	client.request(t, "disconnect", nil)
	client.awaitEvent(t, "terminated")
	pw.Close()
	<-done
}

func TestEvaluateWatchContextStillErrorsWithoutFrame(t *testing.T) {
	fake := browser.NewFake()

	adapterOut := &syncBuffer{}

	pr, pw := io.Pipe()
	client := newTestClient(pw, adapterOut)

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, Options{Reader: pr, Writer: adapterOut, Browser: fake})
	}()

	client.request(t, "initialize", nil)
	client.awaitEvent(t, "initialized")
	client.request(t, "launch", map[string]any{"url": "http://x"})

	resp := client.request(t, "evaluate", map[string]any{
		"expression": "someIdent",
		"context":    "watch",
	})

	if resp.Success {
		t.Error("watch evaluate without paused frame should still fail explicitly")
	}

	client.request(t, "disconnect", nil)
	client.awaitEvent(t, "terminated")
	pw.Close()
	<-done
}
