package api

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// constValues returns the string values of the constants of the named type declared in the
// file, so that tests can compare a list somewhere else with what the code declares.
func constValues(t *testing.T, file, typeName string) map[string]bool {
	t.Helper()
	parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	values := map[string]bool{}
	ast.Inspect(parsed, func(n ast.Node) bool {
		spec, ok := n.(*ast.ValueSpec)
		if !ok {
			return true
		}
		if ident, ok := spec.Type.(*ast.Ident); !ok || ident.Name != typeName {
			return true
		}
		for _, value := range spec.Values {
			unquoted, err := strconv.Unquote(value.(*ast.BasicLit).Value)
			if err != nil {
				t.Fatal(err)
			}
			values[unquoted] = true
		}
		return true
	})
	if len(values) == 0 {
		t.Fatalf("%s has no constants of type %s", file, typeName)
	}
	return values
}

// spelledOut lists the places in the package's code where a string literal is exactly one of the
// values: a bare spelling that a typo would silently break, where the constant should be used.
// Tests are skipped, and so are the excluded files: the one with the constants and those that use
// the same words for something else.
func spelledOut(t *testing.T, values map[string]bool, excluded ...string) []string {
	t.Helper()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") || slices.Contains(excluded, file) {
			continue
		}
		fileSet := token.NewFileSet()
		parsed, err := parser.ParseFile(fileSet, file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(parsed, func(n ast.Node) bool {
			literal, ok := n.(*ast.BasicLit)
			if !ok || literal.Kind != token.STRING {
				return true
			}
			if unquoted, err := strconv.Unquote(literal.Value); err == nil && values[unquoted] {
				found = append(found, fileSet.Position(literal.Pos()).String()+" "+literal.Value)
			}
			return true
		})
	}
	return found
}
