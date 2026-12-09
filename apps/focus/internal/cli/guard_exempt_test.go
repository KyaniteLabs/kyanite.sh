package cli

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// stdinReaders consume a reply typed by a human. A call to any of them, or
// any reference to os.Stdin, means the enclosing command can wait on a
// person for as long as the person takes.
var stdinReaders = map[string]bool{
	"confirmYesNo": true,
	"fmt.Scan":     true,
	"fmt.Scanf":    true,
	"fmt.Scanln":   true,
}

// TestInteractiveCommandsCoverStdinReaders locks the guard's exemption list
// against the next miss (kanban t_8b25250e SEC-1: `focus template delete`
// and `focus config reset` prompt for y/N but were bounded, so the guard
// killed a human who was still answering).
//
// It reads this package's source, finds every command whose Run reaches
// stdin, and requires each of them to be in interactiveCommands. The scan
// is cross-checked against the command tree cobra really registers, and
// the exemption list is checked for stale names, so a new prompting
// command, a renamed one and an obsolete entry all fail here.
func TestInteractiveCommandsCoverStdinReaders(t *testing.T) {
	src := parsePackage(t)

	scanned := src.commandPaths()
	if got, want := strings.Join(scanned, "\n"), strings.Join(liveCommandPaths(), "\n"); got != want {
		t.Fatalf("source scan and the registered command tree disagree.\n--- scanned ---\n%s\n--- registered ---\n%s\n"+
			"Extend the scan in this test to cover how the new command is declared.", got, want)
	}

	var missing []string
	for _, path := range scanned {
		if !src.reachesStdin(path) {
			continue
		}
		if !interactiveCommands[path] {
			missing = append(missing, path)
		}
	}
	if len(missing) > 0 {
		t.Fatalf("these commands read stdin but are NOT exempt from the command guard,\n"+
			"so it will kill them while a human is answering. Add them to interactiveCommands\n"+
			"in guard.go:\n  %s", strings.Join(missing, "\n  "))
	}

	var stale []string
	for path := range interactiveCommands {
		if !hasPath(scanned, path) {
			stale = append(stale, path)
		}
	}
	if len(stale) > 0 {
		sort.Strings(stale)
		t.Fatalf("interactiveCommands names commands that do not exist:\n  %s", strings.Join(stale, "\n  "))
	}
}

// TestGuardExemptsConfirmationPrompts names the confirmation prompts
// explicitly, so the reason for each entry stays readable next to the scan.
func TestGuardExemptsConfirmationPrompts(t *testing.T) {
	for _, path := range []string{
		"focus remove",
		"focus bulk delete",
		"focus template delete",
		"focus config reset",
		"focus mcp-server",
	} {
		if !interactiveCommands[path] {
			t.Errorf("%q prompts for confirmation and must be exempt from the command guard", path)
		}
	}
}

// liveCommandPaths is what cobra actually registered.
func liveCommandPaths() []string {
	var walk func(cmd *cobra.Command)
	seen := map[string]bool{}
	walk = func(cmd *cobra.Command) {
		seen[cmd.CommandPath()] = true
		for _, child := range cmd.Commands() {
			walk(child)
		}
	}
	walk(rootCmd)

	var paths []string
	for path := range seen {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	return paths
}

type commandInfo struct {
	use string // first word of Use
	run *ast.FuncLit
	fn  string // named Run/RunE handler
}

// packageSource is the command tree and the call graph of package cli, read
// from source. Function keys are the declared name for functions and
// "method:Name" for methods.
type packageSource struct {
	commands map[string]*commandInfo
	children map[string][]string
	bodies   map[string]ast.Node
	calls    map[string]map[string]bool
	byPath   map[string]*commandInfo
}

func (s *packageSource) commandPaths() []string {
	paths := map[string]string{"rootCmd": "focus"}
	var queue = []string{"rootCmd"}
	for len(queue) > 0 {
		name := queue[0]
		queue = queue[1:]
		for _, child := range s.children[name] {
			info, ok := s.commands[child]
			if !ok {
				panic("unregistered child " + child) // parsePackage already rejected this
			}
			paths[child] = paths[name] + " " + info.use
			queue = append(queue, child)
		}
	}

	var out []string
	for name, path := range paths {
		if info := s.commands[name]; info != nil {
			s.byPath[path] = info
		}
		out = append(out, path)
	}
	sort.Strings(out)
	return out
}

// reachesStdin reports whether the command's Run, or any package function
// it calls, reads stdin.
func (s *packageSource) reachesStdin(path string) bool {
	info := s.byPath[path]
	if info == nil {
		return false // a group command with no Run of its own
	}

	visited := map[string]bool{}
	var queue []string
	if info.run != nil {
		if touchesStdin(info.run) {
			return true
		}
		queue = append(queue, calledNames(info.run)...)
	}
	if info.fn != "" {
		queue = append(queue, info.fn)
	}
	for len(queue) > 0 {
		name := queue[0]
		queue = queue[1:]
		if visited[name] || s.bodies[name] == nil {
			continue
		}
		visited[name] = true
		if touchesStdin(s.bodies[name]) {
			return true
		}
		for _, callee := range sortedKeys(s.calls[name]) {
			queue = append(queue, callee)
		}
	}
	return false
}

// parsePackage reads the non-test sources of this package.
func parsePackage(t *testing.T) *packageSource {
	t.Helper()

	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot locate the guard test source file")
	}
	entries, err := os.ReadDir(filepath.Dir(file))
	if err != nil {
		t.Fatalf("reading package dir: %v", err)
	}

	s := &packageSource{
		commands: map[string]*commandInfo{},
		children: map[string][]string{},
		bodies:   map[string]ast.Node{},
		calls:    map[string]map[string]bool{},
		byPath:   map[string]*commandInfo{},
	}

	fset := token.NewFileSet()
	var files []*ast.File
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(fset, filepath.Join(filepath.Dir(file), name), nil, 0)
		if err != nil {
			t.Fatalf("parsing %s: %v", name, err)
		}
		files = append(files, parsed)
	}

	// Pass 1: declared commands, parent links, function bodies.
	for _, f := range files {
		ast.Inspect(f, func(n ast.Node) bool {
			switch node := n.(type) {
			case *ast.GenDecl:
				if node.Tok != token.VAR {
					return true
				}
				for _, spec := range node.Specs {
					values, ok := spec.(*ast.ValueSpec)
					if !ok || len(values.Values) == 0 {
						continue
					}
					for i, ident := range values.Names {
						info, ok := commandLiteral(values.Values[i])
						if !ok {
							continue
						}
						if _, dup := s.commands[ident.Name]; dup {
							t.Fatalf("command %s is declared twice", ident.Name)
						}
						s.commands[ident.Name] = info
					}
				}
			case *ast.CallExpr:
				if sel, ok := node.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "AddCommand" {
					parent, ok := sel.X.(*ast.Ident)
					if !ok {
						return true
					}
					for _, arg := range node.Args {
						child, ok := arg.(*ast.Ident)
						if !ok {
							continue
						}
						s.children[parent.Name] = append(s.children[parent.Name], child.Name)
					}
				}
			case *ast.FuncDecl:
				key := funcKey(node)
				s.bodies[key] = node.Body
				s.calls[key] = map[string]bool{}
				for _, callee := range calledNames(node.Body) {
					s.calls[key][callee] = true
				}
			}
			return true
		})
	}

	// Every attached child must be a declared command the scan understands.
	for parent, kids := range s.children {
		for _, child := range kids {
			if s.commands[child] == nil {
				t.Fatalf("%s is added under %s but is not declared as `var %s = &cobra.Command{...}`; "+
					"extend the scan in this test", child, parent, child)
			}
		}
	}
	return s
}

func funcKey(decl *ast.FuncDecl) string {
	if decl.Recv != nil {
		return "method:" + decl.Name.Name
	}
	return decl.Name.Name
}

// commandLiteral recognises `&cobra.Command{Use: "...", Run|RunE: ...}`.
func commandLiteral(expr ast.Expr) (*commandInfo, bool) {
	unary, ok := expr.(*ast.UnaryExpr)
	if !ok || unary.Op != token.AND {
		return nil, false
	}
	lit, ok := unary.X.(*ast.CompositeLit)
	if !ok {
		return nil, false
	}
	if sel, ok := lit.Type.(*ast.SelectorExpr); !ok || sel.Sel.Name != "Command" {
		return nil, false
	}

	info := &commandInfo{}
	var handlers int
	for _, elt := range lit.Elts {
		kv, ok := elt.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		key, _ := kv.Key.(*ast.Ident)
		switch key.Name {
		case "Use":
			basic, ok := kv.Value.(*ast.BasicLit)
			if !ok || basic.Kind != token.STRING {
				return nil, false
			}
			use, err := strconv.Unquote(basic.Value)
			if err != nil {
				return nil, false
			}
			info.use = strings.Fields(use)[0]
		case "Run", "RunE":
			handlers++
			switch handler := kv.Value.(type) {
			case *ast.FuncLit:
				info.run = handler
			case *ast.Ident:
				info.fn = handler.Name
			default:
				return nil, false
			}
		}
	}
	if info.use == "" || handlers > 1 {
		return nil, false
	}
	return info, true
}

// touchesStdin reports whether node reads stdin: a call to a stdin reader,
// or any reference to os.Stdin.
func touchesStdin(node ast.Node) bool {
	found := false
	ast.Inspect(node, func(n ast.Node) bool {
		switch hit := n.(type) {
		case *ast.CallExpr:
			for _, name := range calleeNames(hit) {
				if stdinReaders[name] {
					found = true
				}
			}
		case *ast.SelectorExpr:
			if pkg, ok := hit.X.(*ast.Ident); ok && pkg.Name == "os" && hit.Sel.Name == "Stdin" {
				found = true
			}
		}
		return !found
	})
	return found
}

// calledNames lists the functions and methods node calls, nested closures
// included.
func calledNames(node ast.Node) []string {
	var names []string
	ast.Inspect(node, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok {
			names = append(names, calleeNames(call)...)
		}
		return true
	})
	return names
}

// calleeNames names a call. `runX` stays `runX`; `pkg.Func` becomes
// `pkg.Func`; `x.Method(...)` also becomes `method:Method` so a method on
// a package type is followed regardless of its receiver's name.
func calleeNames(call *ast.CallExpr) []string {
	switch fun := call.Fun.(type) {
	case *ast.Ident:
		return []string{fun.Name}
	case *ast.SelectorExpr:
		names := []string{"method:" + fun.Sel.Name}
		if pkg, ok := fun.X.(*ast.Ident); ok {
			names = append(names, pkg.Name+"."+fun.Sel.Name)
		}
		return names
	}
	return nil
}

func sortedKeys(set map[string]bool) []string {
	var keys []string
	for key := range set {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func hasPath(all []string, want string) bool {
	for _, have := range all {
		if have == want {
			return true
		}
	}
	return false
}
