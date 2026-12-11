package compiler

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const socketHooksHarness = `const sockets = [];
const timers = [];
globalThis.window = { location: { protocol: 'http:', host: 'localhost' }, addEventListener() {} };
globalThis.document = { readyState: 'complete' };
globalThis.setTimeout = (fn) => { timers.push(fn); return timers.length; };
globalThis.WebSocket = class {
  constructor(url) { this.url = url; this.readyState = 0; sockets.push(this); }
  send() {}
  close() { this.readyState = 3; if (this.onclose) this.onclose(); }
};
require(process.argv[2]);
const open = (index) => { sockets[index].readyState = 1; sockets[index].onopen(); };
const drop = (index) => { sockets[index].readyState = 3; sockets[index].onclose(); };
open(0);
drop(0);
timers.shift()();
drop(1);
timers.shift()();
open(2);
console.log('sockets ' + sockets.length);
`

func TestSocketHooksReportConnectAndReconnect(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available")
	}

	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}

	t.Setenv("SOVA_HOME", root)

	dir := t.TempDir()
	c := New()
	c.SetBuildConfig("build_config", rawWireTestConfig{src: dir})
	c.AddSource("app.sova", `package app on frontend

import "std/rpc"

wire func notify(text: string) {
    println("pushed " + text)
}

func main() {
    println("before " + (rpc.isConnected() as string))
    rpc.onConnect(func(reconnected: bool) {
        println("open reconnected=" + (reconnected as string) + " connected=" + (rpc.isConnected() as string))
    })
    let stop = rpc.onDisconnect(func() {
        println("close connected=" + (rpc.isConnected() as string))
    })
    rpc.onConnect(func(reconnected: bool) {
        if reconnected {
            stop()
        }
    })
}
`)

	if err := c.Compile(); err != nil {
		c.Diag.Print()
		t.Fatalf("compile: %v", err)
	}

	if c.Diag.Errored() {
		c.Diag.Print()
		t.Fatalf("compile produced errors")
	}

	harness := filepath.Join(dir, "harness.cjs")
	if err := os.WriteFile(harness, []byte(socketHooksHarness), 0o644); err != nil {
		t.Fatal(err)
	}

	bundle := filepath.Join(dir, "bundle.cjs")
	emitted, err := os.ReadFile(filepath.Join(dir, ".output", "output.js"))
	if err != nil {
		t.Fatalf("emitted js missing: %v", err)
	}

	if err := os.WriteFile(bundle, emitted, 0o644); err != nil {
		t.Fatal(err)
	}

	out, err := exec.Command(node, harness, bundle).CombinedOutput()
	if err != nil {
		t.Fatalf("node failed: %v\n%s", err, out)
	}

	want := strings.Join([]string{
		"before false",
		"open reconnected=false connected=true",
		"close connected=false",
		"open reconnected=true connected=true",
		"sockets 3",
		"",
	}, "\n")
	if string(out) != want {
		t.Fatalf("unexpected output:\n%s\nwant:\n%s", out, want)
	}
}
