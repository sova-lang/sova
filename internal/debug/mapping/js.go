package mapping

import (
	"path/filepath"
	"strings"

	"sova/internal/debug/sidecar"
	"sova/internal/debug/sourcemap"
)

// JSMapper is the frontend adapter's Mapper — walks a Source
// Map v3 index for position translation and a sidecar Doc for
// sym / scope / type resolution. Either side may be nil; the
// Mapper degrades gracefully (returns ok=false instead of
// panicking).
type JSMapper struct {
	sm      *sourcemap.SourceMap
	smIndex *sourcemap.Index
	doc     *sidecar.Doc

	fileMarker string

	scopes []ScopeInfo
}

// NewJS wires a source-map + sidecar into a JS-side Mapper.
// Either argument can be nil.
func NewJS(sm *sourcemap.SourceMap, doc *sidecar.Doc) *JSMapper {
	m := &JSMapper{sm: sm, doc: doc}
	if sm != nil {
		m.smIndex = sourcemap.NewIndex(sm)
		m.fileMarker = sm.File
	}

	if doc != nil {
		m.scopes = make([]ScopeInfo, 0, len(doc.Scopes))
		for _, s := range doc.Scopes {
			m.scopes = append(m.scopes, ScopeInfo{
				ID:        s.ID,
				Parent:    s.Parent,
				Kind:      string(s.Kind),
				File:      s.File,
				StartLine: s.StartLine,
				EndLine:   s.EndLine,
			})
		}
	}

	return m
}

// SovaToTarget resolves a Sova position to a JS position via
// the source map. The Sova path is looked up by exact match,
// suffix, then basename — matches the fallback ladder DAP
// IDEs use when they send absolute paths for source that the
// map recorded as relative.
func (m *JSMapper) SovaToTarget(pos Position) (Position, bool) {
	if m == nil || m.smIndex == nil || !pos.Valid() {
		return Position{}, false
	}

	source := resolveSourceKey(pos.File, m.sm.Sources)
	if source == "" {
		return Position{}, false
	}

	gen, ok := m.smIndex.GeneratedPositionFor(sourcemap.Position{
		File:   source,
		Line:   pos.Line,
		Column: pos.Column,
	})
	if !ok {
		return Position{}, false
	}

	return Position{File: m.fileMarker, Line: gen.Line, Column: gen.Column}, true
}

// TargetToSova is the reverse — a JS position back into Sova.
// Used to translate paused-frame positions for the IDE.
func (m *JSMapper) TargetToSova(pos Position) (Position, bool) {
	if m == nil || m.smIndex == nil || pos.Line <= 0 {
		return Position{}, false
	}

	orig, ok := m.smIndex.OriginalPositionFor(sourcemap.Position{
		Line:   pos.Line,
		Column: pos.Column,
	})
	if !ok {
		return Position{}, false
	}

	return Position{File: orig.File, Line: orig.Line, Column: orig.Column}, true
}

// ResolveSym looks the mangled name up in the sidecar.
func (m *JSMapper) ResolveSym(mangled string) (SymInfo, bool) {
	if m == nil || m.doc == nil {
		return SymInfo{}, false
	}

	s, ok := m.doc.Syms[mangled]
	if !ok {
		return SymInfo{}, false
	}

	return SymInfo{
		Original: s.Original,
		Type:     s.Type,
		Scope:    s.Scope,
		Kind:     string(s.Kind),
	}, true
}

// FindMangled searches the sidecar for the mangled emit-side
// name of an original Sova identifier. When atFile / atLine
// point at a paused position, the innermost enclosing scope
// wins over outer ones so shadowing does what it should.
func (m *JSMapper) FindMangled(original, atFile string, atLine int) (string, bool) {
	if m == nil || m.doc == nil {
		return "", false
	}

	scopeDepth := map[int]int{0: 0}
	if atFile != "" && atLine > 0 {
		current := 0
		for _, s := range m.doc.Scopes {
			if s.File != "" && s.File != atFile && !strings.HasSuffix(atFile, s.File) && !strings.HasSuffix(s.File, atFile) {
				continue
			}

			if atLine < s.StartLine || atLine > s.EndLine {
				continue
			}

			if s.ID > current {
				current = s.ID
			}
		}

		byID := map[int]sidecar.Scope{}
		for _, s := range m.doc.Scopes {
			byID[s.ID] = s
		}

		depth := 1
		for cur := current; cur != 0; {
			scopeDepth[cur] = depth
			depth++

			p := byID[cur]
			cur = p.Parent
		}
	}

	best := ""
	bestDepth := -1
	for mangled, sym := range m.doc.Syms {
		if sym.Original != original {
			continue
		}

		if d, ok := scopeDepth[sym.Scope]; ok && d > bestDepth {
			best = mangled
			bestDepth = d
		}
	}

	if best != "" {
		return best, true
	}

	for mangled, sym := range m.doc.Syms {
		if sym.Original == original {
			return mangled, true
		}
	}

	return "", false
}

// Scopes returns the flat scope list.
func (m *JSMapper) Scopes() []ScopeInfo {
	if m == nil {
		return nil
	}

	return m.scopes
}

// Sources returns the source paths declared in the map.
func (m *JSMapper) Sources() []string {
	if m == nil || m.sm == nil {
		return nil
	}

	return m.sm.Sources
}

// ReactiveFields lifts the sidecar's Reactive list into the
// target-agnostic shape adapters consume. Empty when no doc
// is loaded.
func (m *JSMapper) ReactiveFields() []ReactiveFieldInfo {
	if m == nil || m.doc == nil {
		return nil
	}

	out := make([]ReactiveFieldInfo, 0, len(m.doc.Reactive))
	for _, r := range m.doc.Reactive {
		out = append(out, ReactiveFieldInfo{
			Owner:    r.Owner,
			Field:    r.Field,
			Setter:   r.Setter,
			Observer: r.Observer,
		})
	}

	return out
}

// TargetFileMarker is the generated-file name (usually
// "output.js") the Mapper considers 'the target'.
func (m *JSMapper) TargetFileMarker() string {
	if m == nil {
		return ""
	}

	return m.fileMarker
}

func resolveSourceKey(path string, candidates []string) string {
	if path == "" {
		return ""
	}

	for _, s := range candidates {
		if s == path {
			return s
		}
	}

	clean := filepath.Clean(path)
	for _, s := range candidates {
		sc := filepath.Clean(s)
		if strings.HasSuffix(clean, sc) || strings.HasSuffix(sc, clean) {
			return s
		}
	}

	base := filepath.Base(path)
	for _, s := range candidates {
		if filepath.Base(s) == base {
			return s
		}
	}

	return ""
}
