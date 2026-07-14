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
	"sova/internal/debug/sidecar"
)

func TestEvaluateRewritesIdentifierViaSidecar(t *testing.T) {
	project := buildFixtureBundle(t)

	sidecarPath := filepath.Join(project, ".output", "output.js.sova-debug.json")

	doc, err := sidecar.ParseFile(sidecarPath)
	if err != nil {
		t.Fatalf("read sidecar: %v", err)
	}

	var (
		mangledC string
	)

	for m, s := range doc.Syms {
		if s.Original == "c" && s.Kind == "local" {
			mangledC = m
			break
		}
	}

	if mangledC == "" {
		t.Fatalf("sidecar has no 'c' local; syms=%v", doc.Syms)
	}

	fake := browser.NewFake()

	fake.Evaluations = map[string]*browser.CDPRemoteObject{
		mangledC + ".length": {Type: "number", Description: "3"},
	}

	adapterOut := &syncBuffer{}
	pr, pw := io.Pipe()
	client := newTestClient(pw, adapterOut)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, Options{
			Reader: pr, Writer: adapterOut, Browser: fake,
			Logger: func(f string, a ...any) { t.Logf("adapter: "+f, a...) },
		})
	}()

	client.request(t, "initialize", nil)
	client.awaitEvent(t, "initialized")
	client.request(t, "launch", map[string]any{
		"url":         "http://localhost:5173/",
		"projectRoot": project,
	})

	sourcePath := filepath.Join(project, "src", "main.sova")

	client.request(t, "setBreakpoints", map[string]any{
		"source":      map[string]any{"path": sourcePath},
		"breakpoints": []map[string]any{{"line": 5}},
	})

	if len(fake.Breakpoints) == 0 {
		t.Fatal("no CDP BP")
	}

	genLine := fake.Breakpoints[0].LineNumber

	fake.TriggerPaused(ctx, browser.PausedEvent{
		Reason: "breakpoint",
		CallFrames: []browser.CDPFrame{{
			CallFrameID: "cf-0", FunctionName: "hi",
			URL: "http://localhost:5173/output.js", LineNumber: genLine,
		}},
	})

	client.awaitEvent(t, "stopped")

	stack := client.request(t, "stackTrace", map[string]any{"threadId": 1})

	var stackBody dap.StackTraceResponseBody
	decodeBody(t, stack.Body, &stackBody)

	if len(stackBody.StackFrames) == 0 {
		t.Fatal("no frames")
	}

	frameID := stackBody.StackFrames[0].ID

	resp := client.request(t, "evaluate", map[string]any{
		"expression": "c.length",
		"frameId":    frameID,
		"context":    "watch",
	})
	if !resp.Success {
		t.Fatalf("evaluate failed: %s", resp.Message)
	}

	var body dap.EvaluateResponseBody
	decodeBody(t, resp.Body, &body)
	if body.Result != "3" {
		t.Errorf("evaluate result = %q, want 3", body.Result)
	}

	if len(fake.EvaluatedExprs) == 0 {
		t.Fatal("fake never received evaluate call")
	}

	sawLength := false
	for _, sent := range fake.EvaluatedExprs {
		if strings.HasPrefix(sent, mangledC+".length") {
			sawLength = true
			break
		}
	}

	if !sawLength {
		t.Errorf("expected %s.length in CDP evaluate history; got %v", mangledC, fake.EvaluatedExprs)
	}

	client.request(t, "disconnect", nil)
	client.awaitEvent(t, "terminated")
	pw.Close()
	<-done
}

func TestEvaluateRequiresPausedFrame(t *testing.T) {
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

	resp := client.request(t, "evaluate", map[string]any{"expression": "x", "frameId": 1})
	if resp.Success {
		t.Fatal("evaluate without paused frame should fail")
	}

	client.request(t, "disconnect", nil)
	client.awaitEvent(t, "terminated")
	pw.Close()
	<-done
}
