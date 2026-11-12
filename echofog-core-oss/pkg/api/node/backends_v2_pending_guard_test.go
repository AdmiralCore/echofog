package node

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// v2PendingCallsAllowed lists the NodeApi methods the desktop still reaches but that answer
// ErrV2NotBuilt while the node runs protocol 2. Every entry says why it is acceptable in step 0
// ("путь v1" — the caller is a v1-only screen; "метод скрыт" — the caller is behind a protocol
// check and its control is disabled or hidden on v2). A method that is neither must be fixed in
// the interface, not added here.
var v2PendingCallsAllowed = map[string]string{}

var appCallRe = regexp.MustCompile(`\bApp\.([A-Za-z0-9_]+)\(`)

// TestV2PendingBackendIsNotBehindDesktopButtons is the guard for CALLS-DESKTOP-1: an interface
// action must not run into ErrV2NotBuilt. It takes the methods of v2PendingBackend, removes the
// ones a v2 backend defines itself, takes every App.<Method>( call in the desktop sources and
// fails on the remaining intersection unless the method is listed with a reason.
func TestV2PendingBackendIsNotBehindDesktopButtons(t *testing.T) {
	pending := v2PendingMethods(t)
	implemented := v2ImplementingMethods(t)
	for name := range implemented {
		delete(pending, name)
	}
	if len(pending) == 0 {
		t.Fatal("no pending methods found: the guard would pass for the wrong reason")
	}

	calls := desktopAppCalls(t)
	var bad []string
	for name := range calls {
		if !pending[name] {
			continue
		}
		reason, ok := v2PendingCallsAllowed[name]
		if !ok || strings.TrimSpace(reason) == "" {
			bad = append(bad, name)
		}
	}
	sort.Strings(bad)
	if len(bad) == 0 {
		return
	}

	var b strings.Builder
	b.WriteString("these v2 methods answer ErrV2NotBuilt but the desktop calls them:\n")
	for _, name := range bad {
		b.WriteString("  " + name)
		if sites := calls[name]; len(sites) > 0 {
			b.WriteString(" — ")
			b.WriteString(strings.Join(sites, ", "))
		}
		b.WriteString("\n")
	}
	b.WriteString("hide or disable the control on protocol 2, or add an explicit reason to v2PendingCallsAllowed")
	t.Fatal(b.String())
}

// v2PendingMethods returns the NodeApi methods answered by v2PendingBackend (by AST, not by grep).
func v2PendingMethods(t *testing.T) map[string]bool {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, filepath.Join("backends_v2_pending.go"), nil, 0)
	if err != nil {
		t.Fatalf("parse backends_v2_pending.go: %v", err)
	}
	out := map[string]bool{}
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv == nil || len(fn.Recv.List) != 1 {
			continue
		}
		if receiverName(fn.Recv.List[0].Type) == "v2PendingBackend" {
			out[fn.Name.Name] = true
		}
	}
	return out
}

// v2ImplementingMethods returns every method declared by the other v2 backend files. Those
// override the embedded v2PendingBackend, so they are not pending in practice.
func v2ImplementingMethods(t *testing.T) map[string]bool {
	t.Helper()
	files, err := filepath.Glob("backends_v2_*.go")
	if err != nil {
		t.Fatalf("list backends_v2_*.go: %v", err)
	}
	fset := token.NewFileSet()
	out := map[string]bool{}
	for _, name := range files {
		if name == "backends_v2_pending.go" || strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv == nil || len(fn.Recv.List) != 1 {
				continue
			}
			out[fn.Name.Name] = true
		}
	}
	return out
}

func receiverName(expr ast.Expr) string {
	switch e := expr.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.StarExpr:
		return receiverName(e.X)
	}
	return ""
}

// desktopAppCalls collects App.<Method>( call sites from the desktop sources, except the mock
// bridge (it is the development stand-in for every method and is not shipped).
func desktopAppCalls(t *testing.T) map[string][]string {
	t.Helper()
	root := filepath.Join("..", "..", "..", "..", "echofog-desktop-oss", "frontend", "src")
	if _, err := os.Stat(root); err != nil {
		t.Fatalf("desktop sources are not next to the core module: %v", err)
	}
	mock := filepath.Join(root, "lib", "dev", "mock.js")
	out := map[string][]string{}
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		ext := filepath.Ext(path)
		if ext != ".svelte" && ext != ".js" {
			return nil
		}
		if samePath(path, mock) {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			rel = path
		}
		lines := strings.Split(string(data), "\n")
		for i, line := range lines {
			for _, m := range appCallRe.FindAllStringSubmatch(line, -1) {
				site := rel + ":" + strconv.Itoa(i+1)
				out[m[1]] = append(out[m[1]], site)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk desktop sources: %v", err)
	}
	return out
}

func samePath(a, b string) bool {
	aa, err := filepath.Abs(a)
	if err != nil {
		return false
	}
	bb, err := filepath.Abs(b)
	if err != nil {
		return false
	}
	return strings.EqualFold(filepath.Clean(aa), filepath.Clean(bb))
}
