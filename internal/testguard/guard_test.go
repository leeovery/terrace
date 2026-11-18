package testguard_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/testguard"
)

func TestMain(m *testing.M) { testguard.Main(m) }

// unguarded are the packages whose tests don't run under the guard yet, by
// folder from the module's root. It only shrinks: an entry whose package
// has the guard, or no tests, fails the test until it's deleted.
var unguarded = []string{
	"internal/account",
	"internal/cli",
	"internal/config",
	"internal/errkind",
	"internal/git",
	"internal/hcldiag",
	"internal/regularfile",
	"internal/repo",
	"internal/runner",
	"internal/unit",
}

func TestEveryPackageWithTestsRunsThemUnderTheGuard(t *testing.T) {
	missing := unguardedPackages(t, moduleRoot(t))

	allowed := map[string]bool{}
	for _, dir := range unguarded {
		allowed[dir] = false
	}
	for _, dir := range missing {
		if _, ok := allowed[dir]; ok {
			allowed[dir] = true
			continue
		}
		t.Errorf("%s: its tests run without the guard: add func TestMain(m *testing.M) { testguard.Main(m) }", dir)
	}
	for _, dir := range slices.Sorted(maps.Keys(allowed)) {
		if !allowed[dir] {
			t.Errorf("%s: runs its tests under the guard, or has none: delete it from unguarded", dir)
		}
	}
}

func TestTheGuardsCheckFindsAPackageWithoutIt(t *testing.T) {
	root := t.TempDir()
	write(t, root, "go.mod", "module example.com/m\n")
	write(t, root, "guarded/a_test.go", "package guarded\n\nimport (\n\t\"testing\"\n\n\t\"example.com/m/internal/testguard\"\n)\n\nfunc TestMain(m *testing.M) { testguard.Main(m) }\n")
	write(t, root, "bare/a_test.go", "package bare\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) {}\n")
	write(t, root, "own/a_test.go", "package own\n\nimport (\n\t\"os\"\n\t\"testing\"\n)\n\nfunc TestMain(m *testing.M) { os.Exit(m.Run()) }\n")
	write(t, root, "untested/a.go", "package untested\n")
	write(t, root, "testdata/skipped/a_test.go", "package skipped\n")
	write(t, root, "nested/go.mod", "module example.com/nested\n")
	write(t, root, "nested/a_test.go", "package nested\n")

	got := unguardedPackages(t, root)

	if want := []string{"bare", "own"}; !slices.Equal(got, want) {
		t.Errorf("unguardedPackages() = %v, want %v", got, want)
	}
}

// unguardedPackages are the folders under root, the module's, whose tests
// don't run under the guard: none of their test files declares the guard's
// one-line TestMain.
func unguardedPackages(t *testing.T, root string) []string {
	t.Helper()
	tested, guarded := map[string]bool{}, map[string]bool{}
	fset := token.NewFileSet()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case d.IsDir() && path != root && skipped(path, d.Name()):
			return filepath.SkipDir
		case d.IsDir() || !strings.HasSuffix(path, "_test.go"):
			return nil
		}
		dir, err := filepath.Rel(root, filepath.Dir(path))
		if err != nil {
			return err
		}
		dir = filepath.ToSlash(dir)
		tested[dir] = true
		file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		if declaresTheGuard(file) {
			guarded[dir] = true
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, dir := range slices.Sorted(maps.Keys(tested)) {
		if !guarded[dir] {
			out = append(out, dir)
		}
	}
	return out
}

// skipped reports whether the walk skips the folder at path called name:
// test data, vendored code, hidden or underscored folders, and other
// modules.
func skipped(path, name string) bool {
	if name == "testdata" || name == "vendor" || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") {
		return true
	}
	_, err := os.Stat(filepath.Join(path, "go.mod"))
	return err == nil
}

// declaresTheGuard reports whether file declares TestMain as the call
// testguard.Main(m) alone.
func declaresTheGuard(file *ast.File) bool {
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv != nil || fn.Name.Name != "TestMain" || fn.Body == nil || len(fn.Body.List) != 1 {
			continue
		}
		stmt, ok := fn.Body.List[0].(*ast.ExprStmt)
		if !ok {
			continue
		}
		call, ok := stmt.X.(*ast.CallExpr)
		if !ok {
			continue
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			continue
		}
		if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Name == "testguard" && sel.Sel.Name == "Main" {
			return true
		}
	}
	return false
}

func moduleRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("no go.mod above the test's folder")
		}
		dir = parent
	}
}

func write(t *testing.T, root, name, content string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
