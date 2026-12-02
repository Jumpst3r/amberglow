package authz_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// unscopedDBHelpers are db functions that read across every user in the
// deployment. They are legitimate behind an admin gate and a cross-tenant leak
// anywhere else.
//
// GET /api/documents was registered on a route group carrying only
// AuthRequired and ApprovedRequired, and called db.ListDocuments — so any
// approved account could enumerate every document in the deployment, including
// titles, authors, abstracts, DOIs and owner identities. Nothing in the
// frontend called it; it had simply never been given an owner filter.
//
// This test fails if such a call reappears outside the admin surface.
var unscopedDBHelpers = map[string]string{
	"ListDocuments":  "returns every document across all users — use ListDocumentsByUserID",
	"CountDocuments": "counts every document across all users — scope it, or keep it on a public aggregate route",
	"ListAllUsers":   "returns every user — admin only",
}

// packagesAllowedUnscopedAccess may call the helpers above. `admin` is gated by
// AdminRequired; `db` is where they are defined; `bootstrap` and `cmd` wire up
// processes rather than serving user requests.
var packagesAllowedUnscopedAccess = map[string]bool{
	"admin":     true,
	"db":        true,
	"bootstrap": true,
}

// allowedCallSites are individually reviewed exceptions, keyed by
// "package/file.go:Function". Keep this list short and justified.
var allowedCallSites = map[string]string{
	// The landing page shows a global document count as a scale indicator. No
	// per-document data is exposed, only the total.
	"cmd/api/main.go:CountDocuments": "public aggregate count, no per-document data",
}

func TestNoUnscopedDatabaseAccessOutsideAdmin(t *testing.T) {
	root := ".."

	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			if path == root {
				return nil
			}
			// Vendored and generated trees have no bearing on our own rules.
			name := info.Name()
			if name == "vendor" || name == "node_modules" || strings.HasPrefix(name, ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}

		rel, _ := filepath.Rel(root, path)
		pkgDir := filepath.Dir(rel)
		topPkg := strings.SplitN(pkgDir, string(filepath.Separator), 2)[0]
		if packagesAllowedUnscopedAccess[topPkg] {
			return nil
		}

		fset := token.NewFileSet()
		file, perr := parser.ParseFile(fset, path, nil, 0)
		if perr != nil {
			return nil // not our business to fail on unparseable files
		}

		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			pkgIdent, ok := sel.X.(*ast.Ident)
			if !ok || pkgIdent.Name != "db" {
				return true
			}
			reason, flagged := unscopedDBHelpers[sel.Sel.Name]
			if !flagged {
				return true
			}
			if _, allowed := allowedCallSites[rel+":"+sel.Sel.Name]; allowed {
				return true
			}
			t.Errorf(
				"%s:%d calls db.%s outside the admin surface.\n  %s\n"+
					"  If this really is admin-only, move it under a route group carrying "+
					"middleware.AdminRequired; if it is a reviewed exception, add it to allowedCallSites.",
				rel, fset.Position(call.Pos()).Line, sel.Sel.Name, reason,
			)
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatalf("walking the source tree: %v", err)
	}
}
