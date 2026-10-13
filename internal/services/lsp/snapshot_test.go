package lsp

import (
	"testing"

	"go.lsp.dev/uri"
	"go.uber.org/zap"
)

func TestSupersededIdleSnapshotIsCancelled(t *testing.T) {
	session := NewSession(nil, zap.NewNop())
	doc := uri.URI("file:///tmp/a.sova")
	first := session.UpsertOverlay(doc, 1, "a")
	session.UpsertOverlay(doc, 2, "b")

	if first.Context().Err() == nil {
		t.Fatal("superseded snapshot without readers should be cancelled")
	}
}

func TestAcquiredSnapshotSurvivesUntilReleased(t *testing.T) {
	session := NewSession(nil, zap.NewNop())
	doc := uri.URI("file:///tmp/a.sova")
	session.UpsertOverlay(doc, 1, "a")
	held, release := session.Acquire()
	latest := session.UpsertOverlay(doc, 2, "b")

	if held.Context().Err() != nil {
		t.Fatal("acquired snapshot must not be cancelled while in use")
	}

	release()
	if held.Context().Err() == nil {
		t.Fatal("superseded snapshot should be cancelled once released")
	}

	if latest.Context().Err() != nil {
		t.Fatal("current snapshot must stay live")
	}
}
