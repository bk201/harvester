package v1

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// tsFile is the TypeScript version of this package, for the web client.
const tsFile = "../../../../installer-web/src/api/types.gen.ts"

// TestTypeScript keeps the TypeScript types of the web client in line with
// this package. Run it with UPDATE_TS=1 to write them.
func TestTypeScript(t *testing.T) {
	want, err := typescript("types.go")
	require.NoError(t, err)
	if os.Getenv("UPDATE_TS") != "" {
		require.NoError(t, os.WriteFile(tsFile, []byte(want), 0o644))
	}
	got, err := os.ReadFile(tsFile)
	require.NoError(t, err)
	assert.Equal(t, want, string(got), "installer-web/src/api/types.gen.ts is out of date; run UPDATE_TS=1 go test ./pkg/installer/api/v1")
}

// typescript writes the exported string constants and structs of a Go file
// as TypeScript.
func typescript(file string) (string, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, file, nil, parser.ParseComments)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("// Code generated from pkg/installer/api/v1 by TestTypeScript. DO NOT EDIT.\n")
	for _, decl := range f.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok {
			continue
		}
		for _, spec := range gen.Specs {
			switch spec := spec.(type) {
			case *ast.ValueSpec:
				for i, name := range spec.Names {
					if !name.IsExported() || i >= len(spec.Values) {
						continue
					}
					if lit, ok := spec.Values[i].(*ast.BasicLit); ok && lit.Kind == token.STRING {
						fmt.Fprintf(&b, "\nexport const %s = %s\n", name.Name, lit.Value)
					}
				}
			case *ast.TypeSpec:
				st, ok := spec.Type.(*ast.StructType)
				if !ok || !spec.Name.IsExported() {
					continue
				}
				fmt.Fprintf(&b, "\nexport interface %s {\n", spec.Name.Name)
				for _, field := range st.Fields.List {
					if field.Tag == nil || len(field.Names) == 0 {
						continue
					}
					tag, _ := strconv.Unquote(field.Tag.Value)
					name, opts, _ := strings.Cut(reflect.StructTag(tag).Get("json"), ",")
					if name == "" || name == "-" {
						continue
					}
					optional := ""
					if strings.Contains(opts, "omitempty") {
						optional = "?"
					}
					if _, ok := field.Type.(*ast.StarExpr); ok {
						optional = "?"
					}
					fmt.Fprintf(&b, "  %s%s: %s\n", name, optional, tsType(field.Type))
				}
				b.WriteString("}\n")
			}
		}
	}
	return b.String(), nil
}

func tsType(expr ast.Expr) string {
	switch t := expr.(type) {
	case *ast.Ident:
		switch t.Name {
		case "string":
			return "string"
		case "bool":
			return "boolean"
		case "int", "int32", "int64", "uint32", "uint64", "float64":
			return "number"
		}
		return t.Name
	case *ast.StarExpr:
		return tsType(t.X)
	case *ast.ArrayType:
		return tsType(t.Elt) + "[]"
	case *ast.MapType:
		return "Record<" + tsType(t.Key) + ", " + tsType(t.Value) + ">"
	case *ast.SelectorExpr:
		switch t.Sel.Name {
		case "Time":
			// RFC 3339 in JSON.
			return "string"
		case "RawMessage":
			return "unknown"
		}
	}
	return "unknown"
}
