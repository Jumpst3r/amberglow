package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// apiPackages hold the API tier's handlers. They must not run a PDF parser:
// pdfinspect sends PDFs to the ingestion worker instead (SECURITY_REVIEW.md
// F1). parserexec.HardenProcess and SandboxStatus are allowed; they parse
// nothing. Every package under ../../hosted is checked too, when there are any
// (see hostedPackages).
var apiPackages = []string{".", "../../user", "../../mcpserver", "../../admin",
	"../../auth", "../../middleware", "../../conversation", "../../libraryassistant"}

// hostedPackages lists the deployment-specific packages (package ext), which
// the API server may also serve.
func hostedPackages(t *testing.T) []string {
	t.Helper()
	dirs, err := filepath.Glob("../../hosted/*")
	if err != nil {
		t.Fatal(err)
	}
	return dirs
}

var forbiddenParserCalls = map[string]bool{
	"parserexec.Output":             true,
	"parserexec.OutputWithLimits":   true,
	"parserexec.Run":                true,
	"parserexec.Command":            true,
	"parserexec.PDFPageCount":       true,
	"rag.IsTextExtractable":         true,
	"rag.ExtractFirstPageText":      true,
	"rag.ExtractPagesText":          true,
	"rag.ExtractFullText":           true,
	"rag.ExtractFullTextWithMeta":   true,
	"rag.ExtractBboxPagesDebug":     true,
	"rag.ExtractArtifactCandidates": true,
	"rag.GenerateAndStoreThumbnail": true,
}

func TestAPIPackagesDoNotRunPDFParsers(t *testing.T) {
	for _, dir := range append(append([]string{}, apiPackages...), hostedPackages(t)...) {
		files, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		if len(files) == 0 {
			if _, statErr := os.Stat(dir); statErr != nil {
				t.Fatalf("package %s not found; update apiPackages", dir)
			}
		}
		for _, file := range files {
			if strings.HasSuffix(file, "_test.go") {
				continue
			}
			f, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			ast.Inspect(f, func(n ast.Node) bool {
				sel, ok := n.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				if pkg, ok := sel.X.(*ast.Ident); ok && forbiddenParserCalls[pkg.Name+"."+sel.Sel.Name] {
					t.Errorf("%s uses %s.%s: the API tier must not parse PDFs; use pdfinspect", file, pkg.Name, sel.Sel.Name)
				}
				return true
			})
		}
	}
}
