package frontend

import (
	"context"
	"io"
	"path/filepath"
	"testing"
	"time"

	"sova/internal/debug/browser"
	"sova/internal/debug/dap"
)

func TestScopesAndVariablesFlow(t *testing.T) {
	project := buildFixtureBundle(t)

	fake := browser.NewFake()

	fake.Properties = map[string][]browser.CDPProperty{
		"scope-obj-1": {
			{
				Name:  "greeting__abcd",
				Value: &browser.CDPRemoteObject{Type: "string", Description: `"hi world"`},
			},
			{
				Name:  "self__ef",
				Value: &browser.CDPRemoteObject{Type: "object", ObjectID: "child-obj-1", ClassName: "Character", Description: "Character"},
			},
		},
		"child-obj-1": {
			{
				Name:  "name__xy",
				Value: &browser.CDPRemoteObject{Type: "string", Description: `"world"`},
			},
		},
	}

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
	client.request(t, "setBreakpoints", map[string]any{
		"source":      map[string]any{"path": sourcePath},
		"breakpoints": []map[string]any{{"line": 5}},
	})

	if len(fake.Breakpoints) == 0 {
		t.Fatal("no CDP breakpoint fired")
	}

	genLine := fake.Breakpoints[0].LineNumber

	fake.TriggerPaused(ctx, browser.PausedEvent{
		Reason: "breakpoint",
		CallFrames: []browser.CDPFrame{{
			CallFrameID: "cf-0", FunctionName: "hi",
			URL: "http://localhost:5173/output.js", LineNumber: genLine,
			ScopeChain: []browser.CDPScope{
				{Type: "local", ObjectID: "scope-obj-1"},
				{Type: "global", ObjectID: "scope-global"},
			},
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

	scopesResp := client.request(t, "scopes", map[string]any{"frameId": frameID})
	if !scopesResp.Success {
		t.Fatalf("scopes failed: %s", scopesResp.Message)
	}

	var scopesBody dap.ScopesResponseBody
	decodeBody(t, scopesResp.Body, &scopesBody)
	if len(scopesBody.Scopes) != 2 {
		t.Fatalf("want 2 scopes, got %d: %+v", len(scopesBody.Scopes), scopesBody.Scopes)
	}

	if scopesBody.Scopes[0].Name != "Locals" {
		t.Errorf("first scope name = %q, want Locals", scopesBody.Scopes[0].Name)
	}

	if !scopesBody.Scopes[1].Expensive {
		t.Errorf("global scope should be marked expensive")
	}

	localsRef := scopesBody.Scopes[0].VariablesReference
	if localsRef <= 0 {
		t.Fatalf("no variablesReference on Locals scope")
	}

	varsResp := client.request(t, "variables", map[string]any{"variablesReference": localsRef})
	if !varsResp.Success {
		t.Fatalf("variables failed: %s", varsResp.Message)
	}

	var varsBody dap.VariablesResponseBody
	decodeBody(t, varsResp.Body, &varsBody)
	if len(varsBody.Variables) != 2 {
		t.Fatalf("want 2 vars, got %d: %+v", len(varsBody.Variables), varsBody.Variables)
	}

	greetVar := varsBody.Variables[0]
	if greetVar.Value != `"hi world"` {
		t.Errorf("greeting value = %q", greetVar.Value)
	}

	selfVar := varsBody.Variables[1]
	if selfVar.Type != "Character" {
		t.Errorf("self type = %q, want Character", selfVar.Type)
	}

	if selfVar.VariablesReference == 0 {
		t.Fatalf("self object should have a nested variablesReference")
	}

	childResp := client.request(t, "variables", map[string]any{"variablesReference": selfVar.VariablesReference})
	if !childResp.Success {
		t.Fatalf("child variables failed: %s", childResp.Message)
	}

	var childBody dap.VariablesResponseBody
	decodeBody(t, childResp.Body, &childBody)
	if len(childBody.Variables) != 1 || childBody.Variables[0].Value != `"world"` {
		t.Errorf("child vars = %+v", childBody.Variables)
	}

	client.request(t, "disconnect", nil)
	client.awaitEvent(t, "terminated")
	pw.Close()
	<-done
}

func TestVariablesUnknownReferenceFails(t *testing.T) {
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

	resp := client.request(t, "variables", map[string]any{"variablesReference": 9999})
	if resp.Success {
		t.Fatal("unknown reference should fail")
	}

	client.request(t, "disconnect", nil)
	client.awaitEvent(t, "terminated")
	pw.Close()
	<-done
}
