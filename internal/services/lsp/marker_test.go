package lsp

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode"
	"unicode/utf16"

	"go.lsp.dev/jsonrpc2"
	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"
	"go.uber.org/zap"
	"golang.org/x/tools/txtar"
)

func TestMarkers(t *testing.T) {
	archives, err := filepath.Glob(filepath.Join("testdata", "markers", "*.txtar"))
	if err != nil {
		t.Fatal(err)
	}

	if len(archives) == 0 {
		t.Fatal("no marker tests found")
	}

	for _, archive := range archives {
		archive := archive
		name := strings.TrimSuffix(filepath.Base(archive), ".txtar")
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			runMarkerArchive(t, archive)
		})
	}
}

type markerCall struct {
	name string
	args []markerArg
}

type markerArg struct {
	text     string
	isString bool
}

type marker struct {
	call markerCall
	file string
	line int
	code string
}

type markerLocation struct {
	uri   uri.URI
	start protocol.Position
	end   protocol.Position
}

type markerEnv struct {
	t      *testing.T
	ctx    context.Context
	root   string
	server *Server
	client jsonrpc2.Conn
	files  map[string]string
	locs   map[string]markerLocation

	diagMu      sync.Mutex
	diagnostics map[uri.URI][]protocol.Diagnostic
	matched     map[uri.URI]map[int]bool
}

func runMarkerArchive(t *testing.T, path string) {
	archive, err := txtar.ParseFile(path)
	if err != nil {
		t.Fatal(err)
	}

	env := newMarkerEnv(t, archive)
	markers := env.collectMarkers()
	for _, m := range markers {
		if m.call.name == "loc" {
			env.defineLocation(m)
		}
	}

	for _, m := range markers {
		env.run(m)
	}

	env.checkUnmatchedErrors()
}

func newMarkerEnv(t *testing.T, archive *txtar.Archive) *markerEnv {
	root := t.TempDir()
	files := map[string]string{}
	for _, f := range archive.Files {
		if strings.HasPrefix(f.Name, "@") {
			files[f.Name] = string(f.Data)
			continue
		}

		full := filepath.Join(root, filepath.FromSlash(f.Name))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(full, f.Data, 0o644); err != nil {
			t.Fatal(err)
		}

		files[f.Name] = string(f.Data)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)

	clientSide, serverSide := newPipeDuplex()
	done := make(chan int64, 64)
	srv := newServer(jsonrpc2.NewConn(jsonrpc2.NewStream(serverSide)), zap.NewNop())
	srv.terminate = func(int) {}
	srv.diagnosticsDelay = 0
	srv.diagnosticsDone = func(id int64) {
		select {
		case done <- id:
		default:
		}
	}

	go func() { _ = srv.serve(ctx) }()

	env := &markerEnv{
		t:           t,
		ctx:         ctx,
		root:        root,
		server:      srv,
		files:       files,
		locs:        map[string]markerLocation{},
		diagnostics: map[uri.URI][]protocol.Diagnostic{},
		matched:     map[uri.URI]map[int]bool{},
	}

	env.client = jsonrpc2.NewConn(jsonrpc2.NewStream(clientSide))
	env.client.Go(ctx, func(ctx context.Context, reply jsonrpc2.Replier, req jsonrpc2.Request) error {
		if req.Method() == protocol.MethodTextDocumentPublishDiagnostics {
			var params protocol.PublishDiagnosticsParams
			if err := jsonMarshalDecode(req.Params(), &params); err == nil {
				env.diagMu.Lock()
				env.diagnostics[params.URI] = params.Diagnostics
				env.diagMu.Unlock()
			}
		}

		return reply(ctx, nil, nil)
	})

	t.Cleanup(func() {
		_, _ = env.client.Call(context.Background(), protocol.MethodShutdown, nil, nil)
		_ = env.client.Notify(context.Background(), protocol.MethodExit, nil)
	})

	var init protocol.InitializeResult
	caps := protocol.ClientCapabilities{TextDocument: &protocol.TextDocumentClientCapabilities{
		Completion: &protocol.CompletionTextDocumentClientCapabilities{
			CompletionItem: &protocol.CompletionTextDocumentClientCapabilitiesItem{SnippetSupport: true},
		},
	}}
	if _, err := env.client.Call(ctx, protocol.MethodInitialize, &protocol.InitializeParams{RootURI: env.uri(""), Capabilities: caps}, &init); err != nil {
		t.Fatalf("initialize: %v", err)
	}

	_ = env.client.Notify(ctx, protocol.MethodInitialized, &protocol.InitializedParams{})
	for _, name := range env.sortedFiles() {
		if !strings.HasSuffix(name, ".sova") || strings.HasPrefix(name, "@") {
			continue
		}

		_ = env.client.Notify(ctx, protocol.MethodTextDocumentDidOpen, &protocol.DidOpenTextDocumentParams{
			TextDocument: protocol.TextDocumentItem{URI: env.uri(name), LanguageID: "sova", Version: 1, Text: files[name]},
		})
	}

	env.barrier()
	latest := srv.session.Snapshot().ID
	for {
		select {
		case id := <-done:
			if id >= latest {
				env.barrier()
				return env
			}
		case <-ctx.Done():
			t.Fatal("timed out waiting for diagnostics")
		}
	}
}

func (e *markerEnv) barrier() {
	_, _ = e.client.Call(e.ctx, "sova/barrier", nil, nil)
}

func (e *markerEnv) uri(name string) uri.URI {
	return uri.URI("file://" + filepath.ToSlash(filepath.Join(e.root, filepath.FromSlash(name))))
}

func (e *markerEnv) sortedFiles() []string {
	names := make([]string, 0, len(e.files))
	for name := range e.files {
		names = append(names, name)
	}

	sort.Strings(names)
	return names
}

func (e *markerEnv) collectMarkers() []marker {
	var out []marker
	for _, name := range e.sortedFiles() {
		if strings.HasPrefix(name, "@") {
			continue
		}

		for i, line := range strings.Split(e.files[name], "\n") {
			idx := strings.Index(line, "//@")
			if idx < 0 {
				continue
			}

			calls, err := parseMarkerCalls(line[idx+3:])
			if err != nil {
				e.t.Fatalf("%s:%d: %v", name, i+1, err)
			}

			for _, call := range calls {
				out = append(out, marker{call: call, file: name, line: i, code: line[:idx]})
			}
		}
	}

	return out
}

func (e *markerEnv) errorf(m marker, format string, args ...any) {
	e.t.Helper()
	e.t.Errorf("%s:%d: %s: %s", m.file, m.line+1, m.call.name, fmt.Sprintf(format, args...))
}

func (e *markerEnv) locate(m marker, pattern string) (markerLocation, bool) {
	idx := strings.Index(m.code, pattern)
	if idx < 0 {
		e.errorf(m, "pattern %q not found on line", pattern)
		return markerLocation{}, false
	}

	return markerLocation{
		uri:   e.uri(m.file),
		start: protocol.Position{Line: uint32(m.line), Character: utf16Units(m.code[:idx])},
		end:   protocol.Position{Line: uint32(m.line), Character: utf16Units(m.code[:idx+len(pattern)])},
	}, true
}

func (e *markerEnv) defineLocation(m marker) {
	if len(m.call.args) != 2 {
		e.errorf(m, "want loc(name, pattern)")
		return
	}

	if loc, ok := e.locate(m, m.call.args[1].text); ok {
		e.locs[m.call.args[0].text] = loc
	}
}

func (e *markerEnv) namedLocation(m marker, name string) (markerLocation, bool) {
	loc, ok := e.locs[name]
	if !ok {
		e.errorf(m, "unknown location %q", name)
	}

	return loc, ok
}

func (e *markerEnv) run(m marker) {
	switch m.call.name {
	case "loc":
	case "hover":
		e.runHover(m)
	case "def":
		e.runDefinition(m)
	case "refs":
		e.runReferences(m)
	case "diag":
		e.runDiagnostic(m)
	case "complete":
		e.runCompletion(m)
	case "rename":
		e.runRename(m)
	case "renameerr":
		e.runRenameError(m)
	case "highlight":
		e.runHighlight(m)
	case "codeaction":
		e.runCodeAction(m)
	case "rank":
		e.runRank(m)
	case "inlay":
		e.runInlay(m)
	case "lens":
		e.runLens(m)
	case "semtok":
		e.runSemanticToken(m)
	case "extract":
		e.runExtract(m, true)
	case "noextract":
		e.runExtract(m, false)
	case "noinlay":
		e.runNoInlay(m)
	case "typehier":
		e.runTypeHierarchy(m)
	case "selection":
		e.runSelection(m)
	case "snippet":
		e.runSnippet(m)
	default:
		e.errorf(m, "unknown marker")
	}
}

func (e *markerEnv) position(m marker, pattern string) (protocol.TextDocumentPositionParams, bool) {
	loc, ok := e.locate(m, pattern)
	return protocol.TextDocumentPositionParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: loc.uri},
		Position:     loc.start,
	}, ok
}

func (e *markerEnv) runHover(m marker) {
	if len(m.call.args) != 2 {
		e.errorf(m, "want hover(pattern, substring)")
		return
	}

	pos, ok := e.position(m, m.call.args[0].text)
	if !ok {
		return
	}

	var result *protocol.Hover
	if _, err := e.client.Call(e.ctx, protocol.MethodTextDocumentHover, &protocol.HoverParams{TextDocumentPositionParams: pos}, &result); err != nil {
		e.errorf(m, "request failed: %v", err)
		return
	}

	if result == nil {
		e.errorf(m, "no hover")
		return
	}

	if want := m.call.args[1].text; !strings.Contains(result.Contents.Value, want) {
		e.errorf(m, "hover %q does not contain %q", result.Contents.Value, want)
	}
}

func (e *markerEnv) runDefinition(m marker) {
	if len(m.call.args) != 2 {
		e.errorf(m, "want def(pattern, location)")
		return
	}

	pos, ok := e.position(m, m.call.args[0].text)
	want, wantOK := e.namedLocation(m, m.call.args[1].text)
	if !ok || !wantOK {
		return
	}

	var result []protocol.Location
	if _, err := e.client.Call(e.ctx, protocol.MethodTextDocumentDefinition, &protocol.DefinitionParams{TextDocumentPositionParams: pos}, &result); err != nil {
		e.errorf(m, "request failed: %v", err)
		return
	}

	for _, loc := range result {
		if loc.URI == want.uri && loc.Range.Start == want.start {
			return
		}
	}

	e.errorf(m, "got %s, want %s", formatLocations(result), formatLocation(want.uri, want.start))
}

func (e *markerEnv) runReferences(m marker) {
	if len(m.call.args) < 1 {
		e.errorf(m, "want refs(pattern, locations...)")
		return
	}

	pos, ok := e.position(m, m.call.args[0].text)
	if !ok {
		return
	}

	var want []string
	for _, arg := range m.call.args[1:] {
		loc, ok := e.namedLocation(m, arg.text)
		if !ok {
			return
		}

		want = append(want, formatLocation(loc.uri, loc.start))
	}

	var result []protocol.Location
	params := &protocol.ReferenceParams{TextDocumentPositionParams: pos, Context: protocol.ReferenceContext{IncludeDeclaration: true}}
	if _, err := e.client.Call(e.ctx, protocol.MethodTextDocumentReferences, params, &result); err != nil {
		e.errorf(m, "request failed: %v", err)
		return
	}

	var got []string
	for _, loc := range result {
		got = append(got, formatLocation(loc.URI, loc.Range.Start))
	}

	sort.Strings(got)
	sort.Strings(want)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		e.errorf(m, "got\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

func (e *markerEnv) runDiagnostic(m marker) {
	if len(m.call.args) != 2 {
		e.errorf(m, "want diag(pattern, substring)")
		return
	}

	loc, ok := e.locate(m, m.call.args[0].text)
	if !ok {
		return
	}

	want := strings.ToLower(m.call.args[1].text)
	e.diagMu.Lock()
	defer e.diagMu.Unlock()
	for i, d := range e.diagnostics[loc.uri] {
		if d.Range.Start == loc.start && strings.Contains(strings.ToLower(d.Message), want) {
			if e.matched[loc.uri] == nil {
				e.matched[loc.uri] = map[int]bool{}
			}

			e.matched[loc.uri][i] = true
			return
		}
	}

	e.errorf(m, "no diagnostic containing %q at %d:%d; got %s", want, loc.start.Line+1, loc.start.Character+1, formatDiagnostics(e.diagnostics[loc.uri]))
}

func (e *markerEnv) checkUnmatchedErrors() {
	e.diagMu.Lock()
	defer e.diagMu.Unlock()
	for u, items := range e.diagnostics {
		for i, d := range items {
			if d.Severity == protocol.DiagnosticSeverityError && !e.matched[u][i] {
				e.t.Errorf("unexpected error %s:%d:%d: %s", filepath.Base(string(u)), d.Range.Start.Line+1, d.Range.Start.Character+1, d.Message)
			}
		}
	}
}

func (e *markerEnv) runCompletion(m marker) {
	if len(m.call.args) < 2 {
		e.errorf(m, "want complete(pattern, labels...)")
		return
	}

	loc, ok := e.locate(m, m.call.args[0].text)
	if !ok {
		return
	}

	params := &protocol.CompletionParams{TextDocumentPositionParams: protocol.TextDocumentPositionParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: loc.uri},
		Position:     loc.end,
	}}

	var result *protocol.CompletionList
	if _, err := e.client.Call(e.ctx, protocol.MethodTextDocumentCompletion, params, &result); err != nil {
		e.errorf(m, "request failed: %v", err)
		return
	}

	labels := map[string]bool{}
	if result != nil {
		for _, item := range result.Items {
			labels[item.Label] = true
		}
	}

	for _, arg := range m.call.args[1:] {
		if !labels[arg.text] {
			e.errorf(m, "completion lacks %q", arg.text)
		}
	}
}

func utf16Units(s string) uint32 {
	return uint32(len(utf16.Encode([]rune(s))))
}

func formatLocation(u uri.URI, pos protocol.Position) string {
	return fmt.Sprintf("%s:%d:%d", filepath.Base(string(u)), pos.Line+1, pos.Character+1)
}

func formatLocations(locs []protocol.Location) string {
	var out []string
	for _, loc := range locs {
		out = append(out, formatLocation(loc.URI, loc.Range.Start))
	}

	return "[" + strings.Join(out, ", ") + "]"
}

func formatDiagnostics(items []protocol.Diagnostic) string {
	var out []string
	for _, d := range items {
		out = append(out, fmt.Sprintf("%d:%d %q", d.Range.Start.Line+1, d.Range.Start.Character+1, d.Message))
	}

	return "[" + strings.Join(out, ", ") + "]"
}

func parseMarkerCalls(src string) ([]markerCall, error) {
	var calls []markerCall
	i := 0
	skip := func() {
		for i < len(src) && (unicode.IsSpace(rune(src[i])) || src[i] == ',') {
			i++
		}
	}

	for {
		skip()
		if i >= len(src) {
			return calls, nil
		}

		start := i
		for i < len(src) && (unicode.IsLetter(rune(src[i])) || src[i] == '_') {
			i++
		}

		if start == i || i >= len(src) || src[i] != '(' {
			return nil, fmt.Errorf("malformed marker near %q", src[start:])
		}

		call := markerCall{name: src[start:i]}
		i++
		for {
			for i < len(src) && src[i] == ' ' {
				i++
			}

			if i >= len(src) {
				return nil, fmt.Errorf("unterminated marker %s", call.name)
			}

			if src[i] == ')' {
				i++
				break
			}

			if src[i] == ',' {
				i++
				continue
			}

			if src[i] == '"' || src[i] == '`' {
				end := i + 1
				for end < len(src) && src[end] != src[i] {
					if src[end] == '\\' && src[i] == '"' {
						end++
					}

					end++
				}

				if end >= len(src) {
					return nil, fmt.Errorf("unterminated string in %s", call.name)
				}

				text, err := strconv.Unquote(src[i : end+1])
				if err != nil {
					return nil, err
				}

				call.args = append(call.args, markerArg{text: text, isString: true})
				i = end + 1
				continue
			}

			end := i
			for end < len(src) && src[end] != ',' && src[end] != ')' && src[end] != ' ' {
				end++
			}

			call.args = append(call.args, markerArg{text: src[i:end]})
			i = end
		}

		calls = append(calls, call)
	}
}

func (e *markerEnv) rename(m marker, pattern, newName string) (*protocol.WorkspaceEdit, error) {
	pos, ok := e.position(m, pattern)
	if !ok {
		return nil, fmt.Errorf("pattern not found")
	}

	var result *protocol.WorkspaceEdit
	_, err := e.client.Call(e.ctx, protocol.MethodTextDocumentRename, &protocol.RenameParams{TextDocumentPositionParams: pos, NewName: newName}, &result)
	return result, err
}

func (e *markerEnv) runRename(m marker) {
	if len(m.call.args) != 3 {
		e.errorf(m, "want rename(pattern, newName, goldenDir)")
		return
	}

	result, err := e.rename(m, m.call.args[0].text, m.call.args[1].text)
	if err != nil {
		e.errorf(m, "rename failed: %v", err)
		return
	}

	edits := map[uri.URI][]protocol.TextEdit{}
	if result != nil {
		for u, list := range result.Changes {
			edits[u] = append(edits[u], list...)
		}

		for _, change := range result.DocumentChanges {
			edits[change.TextDocument.URI] = append(edits[change.TextDocument.URI], change.Edits...)
		}
	}

	golden := m.call.args[2].text + "/"
	expected := map[string]bool{}
	for name := range e.files {
		if strings.HasPrefix(name, golden) {
			expected[strings.TrimPrefix(name, golden)] = true
		}
	}

	for u, list := range edits {
		name := strings.TrimPrefix(filepath.ToSlash(strings.TrimPrefix(string(u), string(e.uri(""))+"/")), "/")
		want, ok := e.files[golden+name]
		if !ok {
			e.errorf(m, "unexpected edits in %s", name)
			continue
		}

		delete(expected, name)
		if got := applyEdits(e.files[name], list); got != want {
			e.errorf(m, "%s after rename:\n%s\nwant:\n%s", name, got, want)
		}
	}

	for name := range expected {
		e.errorf(m, "expected edits in %s, got none", name)
	}
}

func (e *markerEnv) runRenameError(m marker) {
	if len(m.call.args) != 3 {
		e.errorf(m, "want renameerr(pattern, newName, substring)")
		return
	}

	_, err := e.rename(m, m.call.args[0].text, m.call.args[1].text)
	if err == nil {
		e.errorf(m, "rename to %q succeeded, want error containing %q", m.call.args[1].text, m.call.args[2].text)
		return
	}

	if !strings.Contains(err.Error(), m.call.args[2].text) {
		e.errorf(m, "error %q does not contain %q", err.Error(), m.call.args[2].text)
	}
}

func (e *markerEnv) runHighlight(m marker) {
	if len(m.call.args) < 1 {
		e.errorf(m, "want highlight(pattern, read|write locations...)")
		return
	}

	pos, ok := e.position(m, m.call.args[0].text)
	if !ok {
		return
	}

	var want []string
	for _, arg := range m.call.args[1:] {
		kind, name, found := strings.Cut(arg.text, ":")
		if !found {
			e.errorf(m, "highlight location %q must be kind:name", arg.text)
			return
		}

		loc, ok := e.namedLocation(m, name)
		if !ok {
			return
		}

		want = append(want, kind+" "+formatLocation(loc.uri, loc.start))
	}

	var result []protocol.DocumentHighlight
	params := &protocol.DocumentHighlightParams{TextDocumentPositionParams: pos}
	if _, err := e.client.Call(e.ctx, protocol.MethodTextDocumentDocumentHighlight, params, &result); err != nil {
		e.errorf(m, "request failed: %v", err)
		return
	}

	var got []string
	for _, h := range result {
		kind := "read"
		if h.Kind == protocol.DocumentHighlightKindWrite {
			kind = "write"
		}

		got = append(got, kind+" "+formatLocation(pos.TextDocument.URI, h.Range.Start))
	}

	sort.Strings(got)
	sort.Strings(want)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		e.errorf(m, "got\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

func (e *markerEnv) runCodeAction(m marker) {
	if len(m.call.args) != 3 {
		e.errorf(m, "want codeaction(pattern, title, goldenDir)")
		return
	}

	loc, ok := e.locate(m, m.call.args[0].text)
	if !ok {
		return
	}

	e.diagMu.Lock()
	var context []protocol.Diagnostic
	for _, d := range e.diagnostics[loc.uri] {
		if d.Range.Start == loc.start {
			context = append(context, d)
		}
	}
	e.diagMu.Unlock()

	if len(context) == 0 {
		e.errorf(m, "no diagnostic at pattern")
		return
	}

	params := &protocol.CodeActionParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: loc.uri},
		Range:        context[0].Range,
		Context:      protocol.CodeActionContext{Diagnostics: context},
	}

	var actions []protocol.CodeAction
	if _, err := e.client.Call(e.ctx, protocol.MethodTextDocumentCodeAction, params, &actions); err != nil {
		e.errorf(m, "request failed: %v", err)
		return
	}

	var titles []string
	for _, action := range actions {
		titles = append(titles, action.Title)
		if action.Title != m.call.args[1].text || action.Edit == nil {
			continue
		}

		for u, edits := range action.Edit.Changes {
			name := strings.TrimPrefix(filepath.ToSlash(strings.TrimPrefix(string(u), string(e.uri(""))+"/")), "/")
			golden := m.call.args[2].text + "/" + name
			want, ok := e.files[golden]
			if !ok {
				e.errorf(m, "missing golden file %s", golden)
				continue
			}

			if got := applyEdits(e.files[name], edits); got != want {
				e.errorf(m, "after %q in %s:\n%s\nwant:\n%s", action.Title, name, got, want)
			}
		}

		return
	}

	e.errorf(m, "no action %q, got %q", m.call.args[1].text, titles)
}

func (e *markerEnv) completionItems(m marker, pattern string) []protocol.CompletionItem {
	loc, ok := e.locate(m, pattern)
	if !ok {
		return nil
	}

	params := &protocol.CompletionParams{TextDocumentPositionParams: protocol.TextDocumentPositionParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: loc.uri},
		Position:     loc.end,
	}}

	var result *protocol.CompletionList
	if _, err := e.client.Call(e.ctx, protocol.MethodTextDocumentCompletion, params, &result); err != nil {
		e.errorf(m, "request failed: %v", err)
		return nil
	}

	if result == nil {
		return nil
	}

	return result.Items
}

func (e *markerEnv) runRank(m marker) {
	if len(m.call.args) != 2 {
		e.errorf(m, "want rank(pattern, label)")
		return
	}

	items := e.completionItems(m, m.call.args[0].text)
	if len(items) == 0 {
		e.errorf(m, "no completion items")
		return
	}

	sort.SliceStable(items, func(i, j int) bool { return items[i].SortText < items[j].SortText })
	if items[0].Label != m.call.args[1].text {
		var top []string
		for i := 0; i < len(items) && i < 5; i++ {
			top = append(top, items[i].Label+"="+items[i].SortText)
		}

		e.errorf(m, "top item %q, want %q (top: %v)", items[0].Label, m.call.args[1].text, top)
	}
}

func (e *markerEnv) runSnippet(m marker) {
	if len(m.call.args) != 3 {
		e.errorf(m, "want snippet(pattern, label, insertText)")
		return
	}

	for _, item := range e.completionItems(m, m.call.args[0].text) {
		if item.Label != m.call.args[1].text {
			continue
		}

		got := item.InsertText
		if item.TextEdit != nil {
			got = item.TextEdit.NewText
		}

		if got != m.call.args[2].text || item.InsertTextFormat != protocol.InsertTextFormatSnippet {
			e.errorf(m, "insert %q (format %v), want snippet %q", got, item.InsertTextFormat, m.call.args[2].text)
		}

		return
	}

	e.errorf(m, "no completion item %q", m.call.args[1].text)
}

func (e *markerEnv) inlayHints(m marker, loc markerLocation) []inlayHint {
	var hints []inlayHint
	params := &inlayHintParams{TextDocument: protocol.TextDocumentIdentifier{URI: loc.uri}, Range: protocol.Range{End: protocol.Position{Line: 1 << 20}}}
	if _, err := e.client.Call(e.ctx, "textDocument/inlayHint", params, &hints); err != nil {
		e.errorf(m, "request failed: %v", err)
	}

	return hints
}

func (e *markerEnv) runNoInlay(m marker) {
	loc, ok := e.locate(m, m.call.args[0].text)
	if !ok {
		return
	}

	for _, h := range e.inlayHints(m, loc) {
		if h.Position == loc.start || h.Position == loc.end {
			e.errorf(m, "unexpected hint %q", h.Label)
		}
	}
}

func (e *markerEnv) runInlay(m marker) {
	if len(m.call.args) != 2 {
		e.errorf(m, "want inlay(pattern, label)")
		return
	}

	loc, ok := e.locate(m, m.call.args[0].text)
	if !ok {
		return
	}

	hints := e.inlayHints(m, loc)

	var onLine []string
	for _, h := range hints {
		if h.Position.Line != loc.start.Line {
			continue
		}

		onLine = append(onLine, fmt.Sprintf("%d:%q", h.Position.Character, h.Label))
		if h.Label == m.call.args[1].text && (h.Position == loc.start || h.Position == loc.end) {
			return
		}
	}

	e.errorf(m, "no hint %q at pattern; hints on line: %v", m.call.args[1].text, onLine)
}

func (e *markerEnv) runTypeHierarchy(m marker) {
	if len(m.call.args) < 2 {
		e.errorf(m, "want typehier(pattern, super|sub, names...)")
		return
	}

	pos, ok := e.position(m, m.call.args[0].text)
	if !ok {
		return
	}

	var items []typeHierarchyItem
	if _, err := e.client.Call(e.ctx, "textDocument/prepareTypeHierarchy", pos, &items); err != nil || len(items) != 1 {
		e.errorf(m, "prepare returned %d items (err %v)", len(items), err)
		return
	}

	method := "typeHierarchy/subtypes"
	if m.call.args[1].text == "super" {
		method = "typeHierarchy/supertypes"
	}

	var related []typeHierarchyItem
	if _, err := e.client.Call(e.ctx, method, &typeHierarchyParams{Item: items[0]}, &related); err != nil {
		e.errorf(m, "%s failed: %v", method, err)
		return
	}

	var got, want []string
	for _, item := range related {
		got = append(got, item.Name)
	}

	for _, arg := range m.call.args[2:] {
		want = append(want, arg.text)
	}

	sort.Strings(got)
	sort.Strings(want)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		e.errorf(m, "got %v, want %v", got, want)
	}
}

func (e *markerEnv) runSelection(m marker) {
	if len(m.call.args) < 2 {
		e.errorf(m, "want selection(pattern, texts...)")
		return
	}

	pos, ok := e.position(m, m.call.args[0].text)
	if !ok {
		return
	}

	var ranges []selectionRange
	params := &selectionRangeParams{TextDocument: pos.TextDocument, Positions: []protocol.Position{pos.Position}}
	if _, err := e.client.Call(e.ctx, "textDocument/selectionRange", params, &ranges); err != nil || len(ranges) != 1 {
		e.errorf(m, "selectionRange failed: %v", err)
		return
	}

	mapper := NewMapper(e.files[m.file])
	current := &ranges[0]
	for i, arg := range m.call.args[1:] {
		if current == nil {
			e.errorf(m, "chain ended after %d levels, want %q", i, arg.text)
			return
		}

		got := e.files[m.file][mapper.PositionOffset(current.Range.Start):mapper.PositionOffset(current.Range.End)]
		if got != arg.text {
			e.errorf(m, "level %d is %q, want %q", i, got, arg.text)
			return
		}

		current = current.Parent
	}
}

func (e *markerEnv) runLens(m marker) {
	if len(m.call.args) != 2 {
		e.errorf(m, "want lens(pattern, titleSubstring)")
		return
	}

	loc, ok := e.locate(m, m.call.args[0].text)
	if !ok {
		return
	}

	var lenses []protocol.CodeLens
	params := &protocol.CodeLensParams{TextDocument: protocol.TextDocumentIdentifier{URI: loc.uri}}
	if _, err := e.client.Call(e.ctx, protocol.MethodTextDocumentCodeLens, params, &lenses); err != nil {
		e.errorf(m, "request failed: %v", err)
		return
	}

	var titles []string
	for _, lens := range lenses {
		if lens.Range.Start.Line != loc.start.Line || lens.Command == nil {
			continue
		}

		titles = append(titles, lens.Command.Title)
		if strings.Contains(lens.Command.Title, m.call.args[1].text) {
			return
		}
	}

	e.errorf(m, "no lens containing %q on line; got %q", m.call.args[1].text, titles)
}

func (e *markerEnv) runSemanticToken(m marker) {
	if len(m.call.args) < 2 {
		e.errorf(m, "want semtok(pattern, type, modifiers...)")
		return
	}

	loc, ok := e.locate(m, m.call.args[0].text)
	if !ok {
		return
	}

	var result protocol.SemanticTokens
	params := &protocol.SemanticTokensParams{TextDocument: protocol.TextDocumentIdentifier{URI: loc.uri}}
	if _, err := e.client.Call(e.ctx, protocol.MethodSemanticTokensFull, params, &result); err != nil {
		e.errorf(m, "request failed: %v", err)
		return
	}

	line, start := uint32(0), uint32(0)
	for i := 0; i+4 < len(result.Data); i += 5 {
		if result.Data[i] > 0 {
			start = 0
		}

		line += result.Data[i]
		start += result.Data[i+1]
		if line != loc.start.Line || start != loc.start.Character {
			continue
		}

		typ := semanticTokenLegend[result.Data[i+3]]
		var mods []string
		for bit, name := range semanticModifierLegend {
			if result.Data[i+4]&(1<<bit) != 0 {
				mods = append(mods, name)
			}
		}

		var want []string
		for _, arg := range m.call.args[2:] {
			want = append(want, arg.text)
		}

		if typ != m.call.args[1].text || strings.Join(mods, ",") != strings.Join(want, ",") {
			e.errorf(m, "got %s %v, want %s %v", typ, mods, m.call.args[1].text, want)
		}

		return
	}

	e.errorf(m, "no semantic token at pattern")
}

func (e *markerEnv) runExtract(m marker, want bool) {
	if len(m.call.args) < 3 {
		e.errorf(m, "want extract(startLoc, endLoc, title[, goldenDir])")
		return
	}

	from, ok1 := e.namedLocation(m, m.call.args[0].text)
	to, ok2 := e.namedLocation(m, m.call.args[1].text)
	if !ok1 || !ok2 {
		return
	}

	params := &protocol.CodeActionParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: from.uri},
		Range:        protocol.Range{Start: from.start, End: to.end},
	}

	var actions []protocol.CodeAction
	if _, err := e.client.Call(e.ctx, protocol.MethodTextDocumentCodeAction, params, &actions); err != nil {
		e.errorf(m, "request failed: %v", err)
		return
	}

	for _, action := range actions {
		if action.Title != m.call.args[2].text {
			continue
		}

		if !want {
			e.errorf(m, "%q offered but should not be", action.Title)
			return
		}

		golden := m.call.args[3].text + "/" + m.file
		if got := applyEdits(e.files[m.file], action.Edit.Changes[from.uri]); got != e.files[golden] {
			e.errorf(m, "after %q:\n%s\nwant:\n%s", action.Title, got, e.files[golden])
		}

		return
	}

	if want {
		e.errorf(m, "%q not offered", m.call.args[2].text)
	}
}
