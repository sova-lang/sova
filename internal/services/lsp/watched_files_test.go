package lsp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.lsp.dev/protocol"
	"golang.org/x/tools/txtar"
)

func TestWatchedFileChangeRefreshesDiagnostics(t *testing.T) {
	archive := txtar.Parse([]byte(`-- main.sova --
on shared

func main() {
    print(1)
}
`))
	env := newMarkerEnv(t, archive)
	extra := filepath.Join(env.root, "extra.sova")
	if err := os.WriteFile(extra, []byte("on shared\n\nfunc broken() {\n    missingThing()\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	_ = env.client.Notify(env.ctx, protocol.MethodWorkspaceDidChangeWatchedFiles, &protocol.DidChangeWatchedFilesParams{
		Changes: []*protocol.FileEvent{{URI: env.uri("extra.sova"), Type: protocol.FileChangeTypeCreated}},
	})

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		env.barrier()
		env.diagMu.Lock()
		items := env.diagnostics[env.uri("extra.sova")]
		env.diagMu.Unlock()
		for _, d := range items {
			if strings.Contains(d.Message, "missingThing") {
				return
			}
		}

		time.Sleep(20 * time.Millisecond)
	}

	t.Fatal("new file on disk was never checked")
}
