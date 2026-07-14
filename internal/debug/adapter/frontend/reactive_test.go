package frontend

import (
	"context"
	"encoding/json"
	"io"
	"testing"
	"time"

	"sova/internal/debug/browser"
)

func TestFrontendInstallsReactiveBindingAndGlobalHookOnLaunch(t *testing.T) {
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

	if len(fake.AddedBindings) != 1 || fake.AddedBindings[0] != "__sovaDebugReactiveBinding" {
		t.Errorf("AddBinding history = %v; want [__sovaDebugReactiveBinding]", fake.AddedBindings)
	}

	sawHookInstall := false
	for _, expr := range fake.GlobalEvaluatedExprs {
		if len(expr) > 0 && (contains(expr, "__sovaDebugReactiveChange") && contains(expr, "__sovaDebugReactiveBinding")) {
			sawHookInstall = true
			break
		}
	}

	if !sawHookInstall {
		t.Errorf("no global hook installer evaluated; GlobalEvaluatedExprs=%v", fake.GlobalEvaluatedExprs)
	}

	client.request(t, "disconnect", nil)
	client.awaitEvent(t, "terminated")
	pw.Close()
	<-done
}

func TestFrontendEmitsSovaReactiveChangeOnBindingFire(t *testing.T) {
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

	payload := `{"owner":"Character","field":"name","oldVal":"Alice","newVal":"Bob"}`
	fake.TriggerBindingCalled(ctx, "__sovaDebugReactiveBinding", payload)

	ev := client.awaitEvent(t, "sova-reactive-change")
	if ev == nil {
		t.Fatal("no sova-reactive-change event emitted")
	}

	raw, _ := json.Marshal(ev.Body)

	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	if body["side"] != "frontend" {
		t.Errorf("side = %v; want frontend", body["side"])
	}

	if body["owner"] != "Character" {
		t.Errorf("owner = %v; want Character", body["owner"])
	}

	if body["field"] != "name" {
		t.Errorf("field = %v; want name", body["field"])
	}

	if body["newVal"] != "Bob" {
		t.Errorf("newVal = %v; want Bob", body["newVal"])
	}

	client.request(t, "disconnect", nil)
	client.awaitEvent(t, "terminated")
	pw.Close()
	<-done
}

func TestFrontendIgnoresOtherBindings(t *testing.T) {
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

	fake.TriggerBindingCalled(ctx, "some-other-binding", `{"foo":"bar"}`)

	if ev := client.awaitEvent(t, "sova-reactive-change"); ev != nil {
		t.Errorf("unexpected sova-reactive-change event for foreign binding: %+v", ev)
	}

	client.request(t, "disconnect", nil)
	client.awaitEvent(t, "terminated")
	pw.Close()
	<-done
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}

	return false
}
