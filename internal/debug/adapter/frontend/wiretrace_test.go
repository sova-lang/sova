package frontend

import (
	"context"
	"encoding/json"
	"io"
	"testing"
	"time"

	"sova/internal/debug/browser"
)

func TestFrontendEmitsSovaWireTraceEventOnPause(t *testing.T) {
	fake := browser.NewFake()

	fake.Evaluations = map[string]*browser.CDPRemoteObject{
		"(typeof globalThis!=='undefined' && globalThis.__sovaCurrentWireTrace) ? globalThis.__sovaCurrentWireTrace() : ''": {
			Type:        "string",
			Description: `"7f3a-abcd"`,
		},
	}

	adapterOut := &syncBuffer{}

	pr, pw := io.Pipe()
	client := newTestClient(pw, adapterOut)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, Options{
			Reader:  pr,
			Writer:  adapterOut,
			Browser: fake,
			Logger:  func(f string, a ...any) { t.Logf("adapter: "+f, a...) },
		})
	}()

	client.request(t, "initialize", nil)
	client.awaitEvent(t, "initialized")
	client.request(t, "launch", map[string]any{"url": "http://x"})

	fake.TriggerPaused(ctx, browser.PausedEvent{
		Reason: "breakpoint",
		CallFrames: []browser.CDPFrame{{
			CallFrameID: "cf-0", FunctionName: "hello",
			URL: "http://x/output.js", LineNumber: 42,
		}},
	})

	client.awaitEvent(t, "stopped")

	ev := client.awaitEvent(t, "sova-wire-trace")
	if ev == nil {
		t.Fatal("no sova-wire-trace event")
	}

	raw, _ := json.Marshal(ev.Body)

	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	if body["side"] != "frontend" {
		t.Errorf("side = %v; want frontend", body["side"])
	}

	if body["trace"] != "7f3a-abcd" {
		t.Errorf("trace = %v; want 7f3a-abcd", body["trace"])
	}

	client.request(t, "disconnect", nil)
	client.awaitEvent(t, "terminated")
	pw.Close()
	<-done
}

func TestFrontendSuppressesSovaWireTraceWhenEmpty(t *testing.T) {
	fake := browser.NewFake()

	fake.Evaluations = map[string]*browser.CDPRemoteObject{
		"(typeof globalThis!=='undefined' && globalThis.__sovaCurrentWireTrace) ? globalThis.__sovaCurrentWireTrace() : ''": {
			Type:        "string",
			Description: `""`,
		},
	}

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

	fake.TriggerPaused(ctx, browser.PausedEvent{
		Reason:     "breakpoint",
		CallFrames: []browser.CDPFrame{{CallFrameID: "cf-0", URL: "http://x/output.js"}},
	})

	client.awaitEvent(t, "stopped")

	if ev := client.awaitEvent(t, "sova-wire-trace"); ev != nil {
		raw, _ := json.Marshal(ev.Body)
		t.Errorf("unexpected sova-wire-trace event when trace is empty: %s", raw)
	}

	client.request(t, "disconnect", nil)
	client.awaitEvent(t, "terminated")
	pw.Close()
	<-done
}
