package frontend

import (
	"context"
	"encoding/json"
	"io"
	"testing"
	"time"

	"sova/internal/debug/browser"
)

func TestSovaComposableTreeReportsInstalledFalseWhenHookAbsent(t *testing.T) {
	fake := browser.NewFake()

	fake.GlobalEvaluations = map[string]*browser.CDPRemoteObject{}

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

	resp := client.request(t, "sovaComposableTree", nil)
	if !resp.Success {
		t.Fatalf("sovaComposableTree failed: %s", resp.Message)
	}

	raw, _ := json.Marshal(resp.Body)

	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	if body["installed"] != false {
		t.Errorf("installed = %v; want false (fake returned no hook)", body["installed"])
	}

	client.request(t, "disconnect", nil)
	client.awaitEvent(t, "terminated")
	pw.Close()
	<-done
}

func TestSovaComposableTreeSurfacesHookResult(t *testing.T) {
	fake := browser.NewFake()

	fake.GlobalEvaluations = map[string]*browser.CDPRemoteObject{}

	fake.EvaluateGlobalOverride = func(expr string) *browser.CDPRemoteObject {
		if !containsSubstr(expr, "__strixDebugTree") {
			return nil
		}

		return &browser.CDPRemoteObject{
			Type:        "string",
			Description: `{"installed":true,"tree":{"type":"App","children":[{"type":"Header"}]}}`,
		}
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

	resp := client.request(t, "sovaComposableTree", nil)
	if !resp.Success {
		t.Fatalf("sovaComposableTree failed: %s", resp.Message)
	}

	raw, _ := json.Marshal(resp.Body)

	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	if body["installed"] != true {
		t.Errorf("installed = %v; want true", body["installed"])
	}

	tree, _ := body["tree"].(map[string]any)
	if tree == nil || tree["type"] != "App" {
		t.Errorf("tree not surfaced correctly: %+v", tree)
	}

	client.request(t, "disconnect", nil)
	client.awaitEvent(t, "terminated")
	pw.Close()
	<-done
}

func containsSubstr(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}

	return false
}
