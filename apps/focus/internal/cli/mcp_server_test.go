package cli

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func createEmptyFile(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(""), mode); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestFindFocusModuleRoot(t *testing.T) {
	t.Run("direct module root", func(t *testing.T) {
		root := t.TempDir()
		createEmptyFile(t, filepath.Join(root, "go.mod"), 0o644)
		createEmptyFile(t, filepath.Join(root, "cmd", "focus-mcp", "main.go"), 0o644)

		got := findFocusModuleRoot(root)
		if got != root {
			t.Fatalf("findFocusModuleRoot(%q) = %q, want %q", root, got, root)
		}
	})

	t.Run("monorepo root with apps/focus", func(t *testing.T) {
		repoRoot := t.TempDir()
		focusRoot := filepath.Join(repoRoot, "apps", "focus")
		createEmptyFile(t, filepath.Join(focusRoot, "go.mod"), 0o644)
		createEmptyFile(t, filepath.Join(focusRoot, "cmd", "focus-mcp", "main.go"), 0o644)

		if got := findFocusModuleRoot(repoRoot); got != focusRoot {
			t.Fatalf("findFocusModuleRoot(%q) = %q, want %q", repoRoot, got, focusRoot)
		}

		subDir := filepath.Join(focusRoot, "cmd", "focus")
		if err := os.MkdirAll(subDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if got := findFocusModuleRoot(subDir); got != focusRoot {
			t.Fatalf("findFocusModuleRoot(%q) = %q, want %q", subDir, got, focusRoot)
		}
	})

	t.Run("directory without focus module", func(t *testing.T) {
		empty := t.TempDir()
		if got := findFocusModuleRoot(empty); got != "" {
			t.Fatalf("findFocusModuleRoot(%q) = %q, want empty", empty, got)
		}
	})
}

func TestResolveMCPServerCommand(t *testing.T) {
	t.Run("prefers sibling focus-mcp binary without source tree or PATH", func(t *testing.T) {
		binDir := t.TempDir()
		workDir := t.TempDir()
		t.Setenv("PATH", t.TempDir())

		focusExe := filepath.Join(binDir, "focus")
		mcpName := "focus-mcp"
		if runtime.GOOS == "windows" {
			focusExe += ".exe"
			mcpName += ".exe"
		}
		mcpBin := filepath.Join(binDir, mcpName)
		createEmptyFile(t, focusExe, 0o755)
		createEmptyFile(t, mcpBin, 0o755)

		cmd, err := resolveMCPServerCommand(focusExe, workDir)
		if err != nil {
			t.Fatalf("resolveMCPServerCommand error: %v", err)
		}
		if cmd.Path != mcpBin {
			t.Fatalf("cmd.Path = %q, want %q", cmd.Path, mcpBin)
		}
		if cmd.Dir != "" {
			t.Fatalf("cmd.Dir = %q, want empty (inherit caller cwd)", cmd.Dir)
		}
	})

	t.Run("falls back to go run ./cmd/focus-mcp from monorepo root", func(t *testing.T) {
		binDir := t.TempDir()
		repoRoot := t.TempDir()
		focusRoot := filepath.Join(repoRoot, "apps", "focus")
		createEmptyFile(t, filepath.Join(focusRoot, "go.mod"), 0o644)
		createEmptyFile(t, filepath.Join(focusRoot, "cmd", "focus-mcp", "main.go"), 0o644)
		t.Setenv("PATH", t.TempDir())

		focusExe := filepath.Join(binDir, "focus")
		createEmptyFile(t, focusExe, 0o755)

		cmd, err := resolveMCPServerCommand(focusExe, repoRoot)
		if err != nil {
			t.Fatalf("resolveMCPServerCommand error: %v", err)
		}
		if cmd.Dir != focusRoot {
			t.Fatalf("cmd.Dir = %q, want %q", cmd.Dir, focusRoot)
		}
		wantArgs := []string{"go", "run", "./cmd/focus-mcp"}
		if len(cmd.Args) != len(wantArgs) {
			t.Fatalf("cmd.Args = %v, want %v", cmd.Args, wantArgs)
		}
		for i, want := range wantArgs {
			if cmd.Args[i] != want {
				t.Fatalf("cmd.Args[%d] = %q, want %q", i, cmd.Args[i], want)
			}
		}
	})

	t.Run("errors when neither binary nor module root exists", func(t *testing.T) {
		binDir := t.TempDir()
		workDir := t.TempDir()
		t.Setenv("PATH", t.TempDir())

		focusExe := filepath.Join(binDir, "focus")
		createEmptyFile(t, focusExe, 0o755)

		if _, err := resolveMCPServerCommand(focusExe, workDir); err == nil {
			t.Fatal("expected error when neither binary nor module root exists, got nil")
		}
	})
}
