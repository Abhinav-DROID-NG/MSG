package archtest

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const module = "github.com/Abhinav-DROID-NG/MSG"

// features are the feature packages. A feature never imports another one.
var features = []string{
	"internal/server/account",
	"internal/server/contacts",
	"internal/server/messaging",
	"internal/server/janitor",
	"internal/client/account",
	"internal/client/contacts",
	"internal/client/messaging",
}

// wiringFiles may import several feature packages to wire them together.
var wiringFiles = []string{
	"cmd/msgd/main.go",
	"cmd/msg/main.go",
	"internal/server/app.go",
	"internal/cli/app.go",
}

type goFile struct {
	path    string // slash path relative to the module root
	pkg     string // slash directory relative to the module root
	test    bool
	imports []string
}

func loadFiles(t *testing.T) []goFile {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("module root not found: %v", err)
	}
	var files []goFile
	fset := token.NewFileSet()
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			if p != root && (strings.HasPrefix(name, ".") || name == "testdata" || name == "bin" || name == "dist") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(name, ".go") {
			return nil
		}
		f, err := parser.ParseFile(fset, p, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		gf := goFile{path: rel, pkg: filepath.ToSlash(filepath.Dir(rel)), test: strings.HasSuffix(name, "_test.go")}
		for _, imp := range f.Imports {
			v, _ := strconv.Unquote(imp.Path.Value)
			gf.imports = append(gf.imports, v)
		}
		files = append(files, gf)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no Go files found")
	}
	return files
}

// internalPath returns the module-relative path of an import, or "".
func internalPath(imp string) string {
	if imp == module {
		return "."
	}
	if strings.HasPrefix(imp, module+"/") {
		return strings.TrimPrefix(imp, module+"/")
	}
	return ""
}

func under(pkg, dir string) bool { return pkg == dir || strings.HasPrefix(pkg, dir+"/") }

func featureOf(pkg string) string {
	for _, f := range features {
		if under(pkg, f) {
			return f
		}
	}
	return ""
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// check returns a description of every rule the file breaks.
func check(f goFile) []string {
	var bad []string
	featureImports := map[string]bool{}
	for _, imp := range f.imports {
		if strings.HasPrefix(imp, "modernc.org/") && f.pkg != "internal/platform/sqlite" {
			bad = append(bad, "only internal/platform/sqlite may import "+imp)
		}
		in := internalPath(imp)
		if in == "" || f.test {
			continue
		}
		switch {
		case under(f.pkg, "internal/proto"):
			bad = append(bad, "proto must not import internal package "+in)
		case under(f.pkg, "internal/mcrypto") && !under(in, "internal/proto"):
			bad = append(bad, "mcrypto may import only proto, not "+in)
		case under(f.pkg, "internal/platform") && !under(in, f.pkg):
			bad = append(bad, "platform packages must not import "+in)
		case under(f.pkg, "internal/server") && under(in, "internal/client"),
			under(f.pkg, "internal/client") && under(in, "internal/server"):
			bad = append(bad, "server and client must not import each other: "+in)
		}
		if ff, fi := featureOf(f.pkg), featureOf(in); ff != "" && fi != "" && ff != fi {
			bad = append(bad, "feature "+ff+" must not import feature "+fi)
		}
		if fi := featureOf(in); fi != "" && fi != featureOf(f.pkg) {
			featureImports[fi] = true
		}
	}
	if len(featureImports) > 1 && !contains(wiringFiles, f.path) {
		bad = append(bad, "only wiring files may import several feature packages")
	}
	return bad
}

func TestImportRules(t *testing.T) {
	for _, f := range loadFiles(t) {
		for _, msg := range check(f) {
			t.Errorf("%s: %s", f.path, msg)
		}
	}
}

func TestRulesDetectViolations(t *testing.T) {
	m := module + "/"
	cases := []goFile{
		{path: "internal/client/api/x.go", pkg: "internal/client/api", imports: []string{"modernc.org/sqlite"}},
		{path: "internal/proto/x.go", pkg: "internal/proto", imports: []string{m + "internal/mcrypto"}},
		{path: "internal/mcrypto/x.go", pkg: "internal/mcrypto", imports: []string{m + "internal/platform/clock"}},
		{path: "internal/platform/clock/x.go", pkg: "internal/platform/clock", imports: []string{m + "internal/proto"}},
		{path: "internal/server/httpx/x.go", pkg: "internal/server/httpx", imports: []string{m + "internal/client/api"}},
		{path: "internal/client/api/x.go", pkg: "internal/client/api", imports: []string{m + "internal/server/httpx"}},
		{path: "internal/server/contacts/x.go", pkg: "internal/server/contacts", imports: []string{m + "internal/server/account"}},
		{path: "internal/cli/commands/x.go", pkg: "internal/cli/commands", imports: []string{m + "internal/client/account", m + "internal/client/contacts"}},
	}
	for _, c := range cases {
		if len(check(c)) == 0 {
			t.Errorf("%s importing %v: violation not detected", c.path, c.imports)
		}
	}
	ok := goFile{path: "internal/server/app.go", pkg: "internal/server",
		imports: []string{m + "internal/server/account", m + "internal/server/contacts"}}
	if v := check(ok); len(v) != 0 {
		t.Errorf("wiring file flagged: %v", v)
	}
}
