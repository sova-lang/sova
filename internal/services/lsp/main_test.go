package lsp

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMain(m *testing.M) {
	if os.Getenv("SOVA_HOME") == "" {
		if root, err := filepath.Abs(filepath.Join("..", "..", "..")); err == nil {
			os.Setenv("SOVA_HOME", root)
		}
	}

	os.Exit(m.Run())
}
