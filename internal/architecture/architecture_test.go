package architecture

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

const modulePath = "github.com/flarexes/gitback"

// layers assigns every package a level. A package may import only packages
// on a strictly lower level, so imports run one way: down. Adding a package
// means choosing its level here, which is the point: the test fails until
// someone decides where the new package belongs.
//
//	0  domain, version, tools     plain data and rules; import nothing of ours
//	1  logging, ghauth, store     one outside concern each: log, GitHub, disk
//	2  config                     settings, built on store and logging
//	3  discovery, doctor, health, mirror, snapshot   the engines
//	4  app                        use-cases: wires the engines together
//	5  cli                        flags and terminal output
//	6  cmd/gitback                main()
var layers = map[string]int{
	"internal/domain":    0,
	"internal/version":   0,
	"internal/tools":     0,
	"internal/logging":   1,
	"internal/ghauth":    1,
	"internal/store":     1,
	"internal/config":    2,
	"internal/discovery": 3,
	"internal/doctor":    3,
	"internal/health":    3,
	"internal/mirror":    3,
	"internal/snapshot":  3,
	"internal/app":       4,
	"internal/cli":       5,
	"cmd/gitback":        6,
}

// sameLayerAllowed lists the few imports between packages on the same level.
// health reports on mirrors, so it reuses the mirror scanner rather than
// duplicating it.
var sameLayerAllowed = map[string][]string{
	"internal/health": {"internal/mirror"},
}

// cliMayImport narrows what the command line may import beyond the layer
// rule. It talks to app, never to the engines or to config directly;
// that is what makes app the single place a use-case is defined.
var cliMayImport = map[string]bool{
	"internal/app":     true,
	"internal/domain":  true, // shared types (PartialError, Progress)
	"internal/doctor":  true, // report types, for printing
	"internal/health":  true, // report types, for printing
	"internal/version": true,
}

// thirdParty confines each outside library to the packages that need it, so
// replacing one touches a known, small set of files.
var thirdParty = map[string][]string{
	"github.com/spf13/cobra":          {"internal/cli"},
	"github.com/spf13/viper":          {"internal/config"},
	"github.com/google/go-github/v88": {"internal/ghauth", "internal/discovery"},
}

// printers are the only packages allowed to touch the terminal. Libraries
// return data and errors, or report through domain.Progress.
var printers = map[string]bool{
	"internal/cli": true,
	"cmd/gitback":  true,
}

// pkg is one package's non-test source, parsed.
type pkg struct {
	dir     string
	files   map[string]*ast.File
	imports map[string]bool
}

func loadPackages(t *testing.T) map[string]*pkg {
	t.Helper()
	root := filepath.Join("..", "..")
	fset := token.NewFileSet()
	pkgs := map[string]*pkg{}

	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			name := d.Name()
			if path != root && (strings.HasPrefix(name, ".") || name == "vendor" || name == "testdata") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		rel, _ := filepath.Rel(root, filepath.Dir(path))
		rel = filepath.ToSlash(rel)

		f, err := parser.ParseFile(fset, path, nil, parser.ParseComments)
		if err != nil {
			return err
		}
		p := pkgs[rel]
		if p == nil {
			p = &pkg{dir: rel, files: map[string]*ast.File{}, imports: map[string]bool{}}
			pkgs[rel] = p
		}
		p.files[path] = f
		for _, imp := range f.Imports {
			v, _ := strconv.Unquote(imp.Path.Value)
			p.imports[v] = true
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return pkgs
}

// ours turns an import path into a module-relative package path, or "" if
// the import is not part of GitBack.
func ours(imp string) string {
	if rest, ok := strings.CutPrefix(imp, modulePath+"/"); ok {
		return rest
	}
	return ""
}

func sorted(m map[string]*pkg) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// Every package must have a level, so a new one cannot slip in unplaced.
func TestEveryPackageHasALayer(t *testing.T) {
	pkgs := loadPackages(t)
	for _, dir := range sorted(pkgs) {
		if dir == "." || dir == "internal/architecture" {
			continue
		}
		if _, ok := layers[dir]; !ok {
			t.Errorf("%s has no level in layers (internal/architecture/architecture_test.go); decide where it belongs", dir)
		}
	}
	for dir := range layers {
		if _, ok := pkgs[dir]; !ok {
			t.Errorf("layers lists %s, which does not exist; remove it", dir)
		}
	}
}

// Imports run downward only.
func TestImportsRunDownward(t *testing.T) {
	pkgs := loadPackages(t)
	for _, dir := range sorted(pkgs) {
		from, ok := layers[dir]
		if !ok {
			continue
		}
		for imp := range pkgs[dir].imports {
			target := ours(imp)
			if target == "" {
				continue
			}
			to, ok := layers[target]
			if !ok {
				continue // reported by TestEveryPackageHasALayer
			}
			switch {
			case to < from:
			case to == from && contains(sameLayerAllowed[dir], target):
			default:
				t.Errorf("%s (level %d) imports %s (level %d): imports must go to a lower level", dir, from, target, to)
			}
		}
	}
}

// The command line reaches everything through app.
func TestCLIGoesThroughApp(t *testing.T) {
	cli := loadPackages(t)["internal/cli"]
	if cli == nil {
		t.Fatal("internal/cli not found")
	}
	for imp := range cli.imports {
		if target := ours(imp); target != "" && !cliMayImport[target] {
			t.Errorf("internal/cli imports %s; reach it through internal/app instead", target)
		}
	}
}

// main() only starts the command line.
func TestMainOnlyStartsCLI(t *testing.T) {
	main := loadPackages(t)["cmd/gitback"]
	if main == nil {
		t.Fatal("cmd/gitback not found")
	}
	for imp := range main.imports {
		if target := ours(imp); target != "" && target != "internal/cli" {
			t.Errorf("cmd/gitback imports %s; main should only call internal/cli", target)
		}
	}
}

// Outside libraries stay in the packages built to wrap them.
func TestThirdPartyIsConfined(t *testing.T) {
	pkgs := loadPackages(t)
	for _, dir := range sorted(pkgs) {
		for imp := range pkgs[dir].imports {
			for lib, allowed := range thirdParty {
				if (imp == lib || strings.HasPrefix(imp, lib+"/")) && !contains(allowed, dir) {
					t.Errorf("%s imports %s; only %s may", dir, lib, strings.Join(allowed, ", "))
				}
			}
		}
	}
}

// Only the command line prints. Everything else returns data or reports
// through domain.Progress.
func TestOnlyCLIPrints(t *testing.T) {
	pkgs := loadPackages(t)
	for _, dir := range sorted(pkgs) {
		if printers[dir] {
			continue
		}
		for path, f := range pkgs[dir].files {
			ast.Inspect(f, func(n ast.Node) bool {
				sel, ok := n.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				id, ok := sel.X.(*ast.Ident)
				if !ok {
					return true
				}
				name := id.Name + "." + sel.Sel.Name
				switch {
				case id.Name == "fmt" && strings.HasPrefix(sel.Sel.Name, "Print"),
					name == "os.Stdout", name == "os.Stderr", name == "os.Stdin":
					t.Errorf("%s uses %s; only internal/cli may touch the terminal (use domain.Progress)", path, name)
				}
				return true
			})
		}
	}
}

// Each package explains itself in one place: its doc.go. A second comment
// directly above a package clause in another file would be merged into the
// package documentation and say it twice.
func TestPackageDocLivesInDocGo(t *testing.T) {
	pkgs := loadPackages(t)
	for _, dir := range sorted(pkgs) {
		if dir == "." {
			continue
		}
		hasDoc := false
		for path, f := range pkgs[dir].files {
			if f.Doc == nil {
				continue
			}
			if filepath.Base(path) != "doc.go" {
				t.Errorf("%s has a package comment; package documentation belongs in %s/doc.go", path, dir)
				continue
			}
			hasDoc = true
		}
		if !hasDoc {
			t.Errorf("%s has no doc.go with a package comment", dir)
		}
	}
}
