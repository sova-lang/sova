package lsp

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type cachedFile struct {
	modTime time.Time
	size    int64
	content string
}

type fileCache struct {
	mu    sync.Mutex
	files map[string]cachedFile
}

func newFileCache() *fileCache {
	return &fileCache{files: map[string]cachedFile{}}
}

func (fc *fileCache) read(path string, info fs.FileInfo) (string, bool) {
	if fc == nil {
		data, err := os.ReadFile(path)
		return string(data), err == nil
	}

	fc.mu.Lock()
	cached, ok := fc.files[path]
	fc.mu.Unlock()
	if ok && cached.size == info.Size() && cached.modTime.Equal(info.ModTime()) {
		return cached.content, true
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}

	fc.mu.Lock()
	fc.files[path] = cachedFile{modTime: info.ModTime(), size: info.Size(), content: string(data)}
	fc.mu.Unlock()
	return string(data), true
}

func (fc *fileCache) walk(root string, out map[string]string, skipHidden bool) {
	seen := map[string]bool{}
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}

		if d.IsDir() {
			if skipHidden && path != root && strings.HasPrefix(d.Name(), ".") {
				return fs.SkipDir
			}

			return nil
		}

		if !strings.HasSuffix(path, ".sova") {
			return nil
		}

		if resolved, err := filepath.EvalSymlinks(path); err == nil {
			path = resolved
		}

		info, err := os.Stat(path)
		if err != nil {
			return nil
		}

		if content, ok := fc.read(path, info); ok {
			out[path] = content
			seen[path] = true
		}

		return nil
	})

	fc.forgetMissing(root, seen)
}

func (fc *fileCache) forgetMissing(root string, seen map[string]bool) {
	if fc == nil {
		return
	}

	prefix := root + string(filepath.Separator)
	fc.mu.Lock()
	defer fc.mu.Unlock()
	for path := range fc.files {
		if strings.HasPrefix(path, prefix) && !seen[path] {
			delete(fc.files, path)
		}
	}
}
