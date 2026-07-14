package frontend

import (
	"context"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"sova/internal/debug/browser"
	"sova/internal/debug/dap"
)

func TestPausedEventProducesStoppedAndStackTraceReturnsSovaFrames(t *testing.T) {
	project := buildFixtureBundle(t)

	fake := browser.NewFake()

	adapterOut := &syncBuffer{}
	pr, pw := io.Pipe()
	client := newTestClient(pw, adapterOut)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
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
	client.request(t, "launch", map[string]any{
		"url":         "http://localhost:5173/",
		"projectRoot": project,
	})

	sourcePath := filepath.Join(project, "src", "main.sova")

	set := client.request(t, "setBreakpoints", map[string]any{
		"source":      map[string]any{"path": sourcePath},
		"breakpoints": []map[string]any{{"line": 5}},
	})
	if !set.Success {
		t.Fatalf("setBreakpoints failed: %s", set.Message)
	}

	if len(fake.Breakpoints) == 0 {
		t.Fatal("no CDP breakpoint fired")
	}

	genLine := fake.Breakpoints[0].LineNumber

	fake.TriggerPaused(ctx, browser.PausedEvent{
		Reason: "breakpoint",
		CallFrames: []browser.CDPFrame{
			{
				CallFrameID:  "cf-0",
				FunctionName: "hi",
				URL:          "http://localhost:5173/output.js",
				LineNumber:   genLine,
				ColumnNumber: 0,
			},
			{
				CallFrameID:  "cf-1",
				FunctionName: "main",
				URL:          "http://localhost:5173/output.js",
				LineNumber:   genLine,
				ColumnNumber: 0,
			},
		},
	})

	stopped := client.awaitEvent(t, "stopped")
	if stopped == nil {
		t.Fatal("no stopped event emitted")
	}

	var stopBody dap.StoppedEventBody
	decodeBody(t, stopped.Body, &stopBody)
	if stopBody.Reason != "breakpoint" || stopBody.ThreadID != 1 {
		t.Errorf("unexpected stopped body: %+v", stopBody)
	}

	stack := client.request(t, "stackTrace", map[string]any{"threadId": 1})
	if !stack.Success {
		t.Fatalf("stackTrace failed: %s", stack.Message)
	}

	var body dap.StackTraceResponseBody
	decodeBody(t, stack.Body, &body)
	if body.TotalFrames != 2 {
		t.Errorf("want 2 frames, got %d", body.TotalFrames)
	}

	if len(body.StackFrames) < 1 {
		t.Fatalf("no frames returned")
	}

	top := body.StackFrames[0]
	if top.Source == nil {
		t.Fatal("top frame has no source")
	}

	if !strings.HasSuffix(top.Source.Path, ".sova") {
		t.Errorf("top frame source is not a .sova file: %s", top.Source.Path)
	}

	if top.Line <= 0 {
		t.Errorf("top frame has non-positive line: %d", top.Line)
	}

	if top.Name != "hi" {
		t.Errorf("top frame name: got %q want %q", top.Name, "hi")
	}

	cont := client.request(t, "continue", map[string]any{"threadId": 1})
	if !cont.Success {
		t.Fatalf("continue failed: %s", cont.Message)
	}

	sawResume := false
	for _, ev := range fake.Events {
		if ev == "resume" {
			sawResume = true
			break
		}
	}

	if !sawResume {
		t.Errorf("continue did not call Browser.Resume; events=%v", fake.Events)
	}

	client.request(t, "disconnect", nil)
	client.awaitEvent(t, "terminated")
	pw.Close()
	<-done
}

func TestStackTraceEmptyBeforePaused(t *testing.T) {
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

	stack := client.request(t, "stackTrace", map[string]any{"threadId": 1})
	if !stack.Success {
		t.Fatalf("stackTrace failed: %s", stack.Message)
	}

	var body dap.StackTraceResponseBody
	decodeBody(t, stack.Body, &body)
	if body.TotalFrames != 0 {
		t.Errorf("want 0 frames pre-pause, got %d", body.TotalFrames)
	}

	client.request(t, "disconnect", nil)
	client.awaitEvent(t, "terminated")
	pw.Close()
	<-done
}
