package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func buildBinary(t *testing.T, pkg, outPath string) {
	t.Helper()
	cmd := exec.Command("go", "build", "-o", outPath, pkg)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build %s: %v\n%s", pkg, err, out)
	}
}

func exeName(base string) string {
	if runtime.GOOS == "windows" {
		return base + ".exe"
	}
	return base
}

func envWithPATH(path string) []string {
	var env []string
	for _, entry := range os.Environ() {
		if strings.HasPrefix(entry, "PATH=") {
			continue
		}
		env = append(env, entry)
	}
	return append(env, "PATH="+path)
}

func assertInitializeResponse(t *testing.T, stdout []byte) {
	t.Helper()
	var resp struct {
		JSONRPC string `json:"jsonrpc"`
		ID      int    `json:"id"`
		Result  *struct {
			ProtocolVersion string `json:"protocolVersion"`
			Capabilities    struct {
				Tools map[string]any `json:"tools"`
			} `json:"capabilities"`
			ServerInfo struct {
				Name    string `json:"name"`
				Version string `json:"version"`
			} `json:"serverInfo"`
		} `json:"result"`
		Error any `json:"error"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(stdout), &resp); err != nil {
		t.Fatalf("decode JSON-RPC initialize response: %v\nraw stdout: %q", err, stdout)
	}
	if resp.Error != nil {
		t.Fatalf("unexpected JSON-RPC error: %v", resp.Error)
	}
	if resp.JSONRPC != "2.0" || resp.ID != 1 {
		t.Fatalf("unexpected envelope: jsonrpc=%q id=%d", resp.JSONRPC, resp.ID)
	}
	if resp.Result == nil {
		t.Fatalf("missing result in initialize response: %s", stdout)
	}
	if resp.Result.ProtocolVersion != "2024-11-05" {
		t.Fatalf("protocolVersion = %q, want 2024-11-05", resp.Result.ProtocolVersion)
	}
	if resp.Result.ServerInfo.Name != "crush-golangci-lint" {
		t.Fatalf("serverInfo.name = %q, want crush-golangci-lint", resp.Result.ServerInfo.Name)
	}
	if resp.Result.Capabilities.Tools == nil {
		t.Fatal("expected capabilities.tools in initialize response")
	}
}

func TestFocusMCPServer_ExitsNonZeroWhenServerCannotStart(t *testing.T) {
	binDir := t.TempDir()
	workDir := t.TempDir()
	focusBin := filepath.Join(binDir, exeName("focus"))
	buildBinary(t, ".", focusBin)

	// Isolate PATH to an empty directory so neither focus-mcp nor go is picked up;
	// workDir also has no go.mod or source tree.
	cmd := exec.Command(focusBin, "mcp-server")
	cmd.Dir = workDir
	cmd.Env = envWithPATH(t.TempDir())
	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	err := cmd.Run()
	if err == nil {
		t.Fatalf("expected non-zero exit code when MCP server cannot start, got exit 0 (stderr: %q)", stderr.String())
	}
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		t.Fatalf("expected *exec.ExitError, got %T: %v", err, err)
	}
	if exitErr.ExitCode() == 0 {
		t.Fatalf("expected non-zero exit code, got 0")
	}
}

func TestFocusMCPServer_ServesInitializeWithoutSourceTreeOrGo(t *testing.T) {
	binDir := t.TempDir()
	workDir := t.TempDir()
	focusBin := filepath.Join(binDir, exeName("focus"))
	mcpBin := filepath.Join(binDir, exeName("focus-mcp"))
	buildBinary(t, ".", focusBin)
	buildBinary(t, "../focus-mcp", mcpBin)

	// Run from a directory with no Go module and with an empty PATH (no go toolchain).
	cmd := exec.Command(focusBin, "mcp-server")
	cmd.Dir = workDir
	cmd.Env = envWithPATH(t.TempDir())
	cmd.Stdin = strings.NewReader("{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"initialize\"}\n")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		t.Fatalf("focus mcp-server failed with sibling binary: %v\nstderr: %s", err, stderr.String())
	}
	assertInitializeResponse(t, stdout.Bytes())
}

func TestFocusMCPServer_ServesInitializeFromRepoAndAppDirs(t *testing.T) {
	binDir := t.TempDir()
	focusBin := filepath.Join(binDir, exeName("focus"))
	buildBinary(t, ".", focusBin)

	focusModuleDir, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	repoRoot := filepath.Dir(filepath.Dir(focusModuleDir))

	// Verify documented README paths exist and stale ./cmd/mcp-server references are gone.
	readmeBytes, err := os.ReadFile(filepath.Join(focusModuleDir, "cmd", "focus-mcp", "README.md"))
	if err != nil {
		t.Fatalf("read focus-mcp README.md: %v", err)
	}
	if strings.Contains(string(readmeBytes), "cmd/mcp-server") {
		t.Fatal("apps/focus/cmd/focus-mcp/README.md still references non-existent cmd/mcp-server")
	}

	for _, tc := range []struct {
		name string
		dir  string
	}{
		{name: "repo_root", dir: repoRoot},
		{name: "apps_focus", dir: focusModuleDir},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.Command(focusBin, "mcp-server")
			cmd.Dir = tc.dir
			cmd.Stdin = strings.NewReader("{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"initialize\"}\n")
			var stdout, stderr bytes.Buffer
			cmd.Stdout = &stdout
			cmd.Stderr = &stderr

			if err := cmd.Run(); err != nil {
				t.Fatalf("focus mcp-server from %s failed: %v\nstderr: %s", tc.dir, err, stderr.String())
			}
			assertInitializeResponse(t, stdout.Bytes())
		})
	}
}
