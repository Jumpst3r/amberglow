package logging

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// stdlibLogAllowed lists the only backend directories that may import the
// standard library log package. Everything else logs through this package so
// that records carry a real level and the request/job they belong to.
var stdlibLogAllowed = []string{
	"logging",       // installs the bridge
	"cmd/dblpindex", // standalone CLI, never runs inside ACA
}

// TestNoStdlibLogOutsideAllowlist keeps unleveled log.Printf calls from
// creeping back in. The bridge would still catch them, but only with a
// guessed level and without request, job or user correlation.
func TestNoStdlibLogOutsideAllowlist(t *testing.T) {
	root := ".."
	fset := token.NewFileSet()
	var offenders []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if strings.HasPrefix(d.Name(), ".") || d.Name() == "testdata" || d.Name() == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		for _, allowed := range stdlibLogAllowed {
			if rel == allowed || strings.HasPrefix(rel, allowed+"/") {
				return nil
			}
		}
		f, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, imp := range f.Imports {
			if p, _ := strconv.Unquote(imp.Path.Value); p == "log" {
				offenders = append(offenders, rel)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(offenders) > 0 {
		t.Fatalf("these files import the standard library \"log\" package; use the logging package "+
			"(logging.Ctx(ctx).Errorf, logging.Warnf, …) or log/slog instead:\n  %s",
			strings.Join(offenders, "\n  "))
	}
}
