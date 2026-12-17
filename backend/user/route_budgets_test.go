package user

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"testing"
)

// Routes that start a parse, an embedding pass or a large write must spend
// from a named rate-limit budget. A route that loses its limiter still works,
// so this reads the registration in handlers.go to catch that.
func TestCostlyRoutesAreRateLimited(t *testing.T) {
	want := map[string]bool{
		"POST /jobs/:jobId/retry":                            true,
		"POST /documents/:id/reindex":                        true,
		"POST /import-zotero/uploads":                        true,
		"PUT /import-zotero/uploads/:uploadId/chunks/:index": true,
		"POST /import-zotero/uploads/:uploadId/complete":     true,
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "handlers.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	limited := map[string]bool{}
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) < 2 {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		lit, ok := call.Args[0].(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return true
		}
		path, _ := strconv.Unquote(lit.Value)
		key := sel.Sel.Name + " " + path
		if !want[key] {
			return true
		}
		for _, arg := range call.Args[1:] {
			mw, ok := arg.(*ast.CallExpr)
			if !ok {
				continue
			}
			if fn, ok := mw.Fun.(*ast.SelectorExpr); ok && fn.Sel.Name == "RateLimiter" {
				limited[key] = true
			}
		}
		return true
	})
	for key := range want {
		if !limited[key] {
			t.Errorf("%s is not behind a RateLimiter", key)
		}
	}
}
