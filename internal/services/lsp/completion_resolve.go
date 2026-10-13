package lsp

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"go.lsp.dev/protocol"
)

type completionDocs struct {
	mu   sync.Mutex
	gen  int
	docs map[string]interface{}
}

func (cd *completionDocs) stash(items []protocol.CompletionItem) {
	cd.mu.Lock()
	defer cd.mu.Unlock()
	cd.gen++
	cd.docs = map[string]interface{}{}
	for i := range items {
		if items[i].Documentation == nil {
			continue
		}

		key := fmt.Sprintf("%d:%d", cd.gen, i)
		cd.docs[key] = items[i].Documentation
		items[i].Documentation = nil
		items[i].Data = map[string]string{"doc": key}
	}
}

func (cd *completionDocs) lookup(key string) (interface{}, bool) {
	cd.mu.Lock()
	defer cd.mu.Unlock()
	doc, ok := cd.docs[key]
	return doc, ok
}

func (s *Server) CompletionResolve(ctx context.Context, item *protocol.CompletionItem) (*protocol.CompletionItem, error) {
	if item == nil {
		return nil, nil
	}

	if data, ok := item.Data.(map[string]interface{}); ok {
		if key, ok := data["doc"].(string); ok && strings.Contains(key, ":") {
			if doc, ok := s.completionDocs.lookup(key); ok {
				item.Documentation = doc
			}
		}
	}

	return item, nil
}
