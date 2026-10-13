package compiler

import (
	"sync"

	"github.com/antlr4-go/antlr/v4"

	"sova/internal/diag"
	"sova/internal/parser"
)

type parseKey struct {
	filename string
	content  string
}

type parsedSource struct {
	mu     sync.Mutex
	tree   parser.IFileContext
	tokens *antlr.CommonTokenStream
	diags  []diag.Diagnostic
	used   uint64
}

type ParseCache struct {
	mu         sync.Mutex
	entries    map[parseKey]*parsedSource
	generation uint64
}

func NewParseCache() *ParseCache {
	return &ParseCache{entries: map[parseKey]*parsedSource{}}
}

func (pc *ParseCache) Sweep() {
	pc.mu.Lock()
	defer pc.mu.Unlock()
	pc.generation++
	for key, entry := range pc.entries {
		if entry.used+2 < pc.generation {
			delete(pc.entries, key)
		}
	}
}

func (pc *ParseCache) Len() int {
	pc.mu.Lock()
	defer pc.mu.Unlock()
	return len(pc.entries)
}

func (pc *ParseCache) get(filename, content string) *parsedSource {
	key := parseKey{filename: filename, content: content}
	pc.mu.Lock()
	entry, ok := pc.entries[key]
	if ok {
		entry.used = pc.generation
		pc.mu.Unlock()
		return entry
	}

	pc.mu.Unlock()
	entry = parseSource(filename, content)
	pc.mu.Lock()
	if existing, ok := pc.entries[key]; ok {
		entry = existing
	} else {
		pc.entries[key] = entry
	}

	entry.used = pc.generation
	pc.mu.Unlock()
	return entry
}

func parseSource(filename, content string) *parsedSource {
	bag := diag.NewBag()
	listener := diag.NewAntlrErrorListener(filename, bag)
	lexer := parser.NewSovaLexer(antlr.NewInputStream(content))
	lexer.RemoveErrorListeners()
	lexer.AddErrorListener(listener)
	tokens := antlr.NewCommonTokenStream(lexer, antlr.TokenDefaultChannel)

	counter := &syntaxErrorCounter{DefaultErrorListener: antlr.NewDefaultErrorListener()}
	fast := parser.NewSovaParser(tokens)
	fast.RemoveErrorListeners()
	fast.AddErrorListener(counter)
	fast.GetInterpreter().SetPredictionMode(antlr.PredictionModeSLL)
	tree := fast.File()
	if counter.count > 0 {
		tokens.Seek(0)
		full := parser.NewSovaParser(tokens)
		full.RemoveErrorListeners()
		full.AddErrorListener(listener)
		tree = full.File()
	}

	return &parsedSource{tree: tree, tokens: tokens, diags: bag.Diagnostics()}
}

type syntaxErrorCounter struct {
	*antlr.DefaultErrorListener
	count int
}

func (s *syntaxErrorCounter) SyntaxError(_ antlr.Recognizer, _ any, _, _ int, _ string, _ antlr.RecognitionException) {
	s.count++
}
