package lsp

import (
	"sync"

	"go.lsp.dev/protocol"

	"sova/internal/diag"
	"sova/internal/ir"
	"sova/internal/services/compiler"
)

const mapperCacheKey = "lsp.mappers"

type mapperCache struct {
	contents map[string]string

	mu      sync.Mutex
	mappers map[string]*Mapper
}

func newMapperCache(c *compiler.CompilerContext) *mapperCache {
	contents := map[string]string{}
	for _, pkg := range c.Packages {
		for _, f := range pkg.Files {
			contents[f.Filename] = f.Content
		}
	}

	return &mapperCache{contents: contents, mappers: map[string]*Mapper{}}
}

func installMapperCache(c *compiler.CompilerContext) {
	c.Cache[mapperCacheKey] = newMapperCache(c)
}

func mappersOf(c *compiler.CompilerContext) *mapperCache {
	if c == nil {
		return nil
	}

	if mc, ok := c.Cache[mapperCacheKey].(*mapperCache); ok {
		return mc
	}

	return nil
}

func (mc *mapperCache) forFile(name string) *Mapper {
	if mc == nil {
		return nil
	}

	mc.mu.Lock()
	defer mc.mu.Unlock()
	if m, ok := mc.mappers[name]; ok {
		return m
	}

	content, ok := mc.contents[name]
	if !ok {
		return nil
	}

	m := NewMapper(content)
	mc.mappers[name] = m
	return m
}

func rangeOf(c *compiler.CompilerContext, span diag.TextSpan) protocol.Range {
	if m := mappersOf(c).forFile(span.File); m != nil {
		return m.SpanRange(span)
	}

	return spanToRange(span)
}

func mapperForHir(c *compiler.CompilerContext, file *ir.File) *Mapper {
	mc := mappersOf(c)
	if mc == nil || file == nil {
		return nil
	}

	for _, pkg := range c.Packages {
		for _, f := range pkg.Files {
			if f.Hir == file {
				return mc.forFile(f.Filename)
			}
		}
	}

	return nil
}

func runeColumn(c *compiler.CompilerContext, file *ir.File, pos protocol.Position) int {
	if m := mapperForHir(c, file); m != nil {
		return m.RuneColumn(pos)
	}

	return int(pos.Character)
}
