package golang

import (
	"go/parser"
	"go/token"
	"strconv"
	"strings"
)

func hasThirdPartyImports(source []byte) bool {
	file, err := parser.ParseFile(token.NewFileSet(), "", source, parser.ImportsOnly)
	if err != nil {
		return false
	}

	for _, spec := range file.Imports {
		path, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}

		if isThirdPartyImportPath(path) {
			return true
		}
	}

	return false
}

func isThirdPartyImportPath(path string) bool {
	first, _, _ := strings.Cut(path, "/")
	return strings.Contains(first, ".")
}
