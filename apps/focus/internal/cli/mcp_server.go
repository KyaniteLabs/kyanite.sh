package cli

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	pterm "github.com/pterm/pterm"
	"github.com/spf13/cobra"
)

var mcpServerCmd = &cobra.Command{
	Use:   "mcp-server",
	Short: "Start the MCP server for golangci-lint integration",
	Long: `Start the Model Context Protocol (MCP) server that provides golangci-lint 
functionality to MCP clients. This allows AI assistants to run linting checks
through the standardized MCP protocol.`,
	Run: func(cmd *cobra.Command, args []string) {
		if err := RunMCPServer(); err != nil {
			pterm.Error.Printf("Failed to start MCP server: %v\n", err)
			os.Exit(1)
		}
	},
}

// RunMCPServer locates and executes the focus-mcp server over stdio.
func RunMCPServer() error {
	var self, wd string
	if p, err := os.Executable(); err == nil {
		self = p
	}
	if d, err := os.Getwd(); err == nil {
		wd = d
	}
	cmd, err := resolveMCPServerCommand(self, wd)
	if err != nil {
		return err
	}
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func resolveMCPServerCommand(executablePath, workingDir string) (*exec.Cmd, error) {
	if binPath := findMCPServerBinary(executablePath); binPath != "" {
		return exec.Command(binPath), nil
	}

	if moduleRoot := findFocusModuleRoot(workingDir); moduleRoot != "" {
		if legacyBin := findExecutableInDir(moduleRoot, legacyMCPBinaryNames()); legacyBin != "" {
			cmd := exec.Command(legacyBin)
			cmd.Dir = moduleRoot
			return cmd, nil
		}
		cmd := exec.Command("go", "run", "./cmd/focus-mcp")
		cmd.Dir = moduleRoot
		return cmd, nil
	}

	return nil, fmt.Errorf("focus-mcp binary not found next to executable or in PATH, and no focus module root (go.mod + cmd/focus-mcp/main.go) found from %q", workingDir)
}

func mcpBinaryNames() []string {
	if runtime.GOOS == "windows" {
		return []string{"focus-mcp.exe", "mcp-server.exe"}
	}
	return []string{"focus-mcp", "mcp-server"}
}

func legacyMCPBinaryNames() []string {
	if runtime.GOOS == "windows" {
		return []string{"mcp-server.exe"}
	}
	return []string{"mcp-server"}
}

func findMCPServerBinary(executablePath string) string {
	names := mcpBinaryNames()

	var dirs []string
	if executablePath != "" {
		dirs = append(dirs, filepath.Dir(executablePath))
		if resolved, err := filepath.EvalSymlinks(executablePath); err == nil {
			resolvedDir := filepath.Dir(resolved)
			if resolvedDir != filepath.Dir(executablePath) {
				dirs = append(dirs, resolvedDir)
			}
		}
	}

	for _, dir := range dirs {
		if bin := findExecutableInDir(dir, names); bin != "" {
			return bin
		}
	}

	primary := names[0]
	if p, err := exec.LookPath(primary); err == nil && isExecutableFile(p) {
		return p
	}
	return ""
}

func findExecutableInDir(dir string, names []string) string {
	for _, name := range names {
		candidate := filepath.Join(dir, name)
		if isExecutableFile(candidate) {
			return candidate
		}
	}
	return ""
}

func isExecutableFile(path string) bool {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	if runtime.GOOS == "windows" {
		return strings.EqualFold(filepath.Ext(path), ".exe")
	}
	return info.Mode()&0o111 != 0
}

func findFocusModuleRoot(startDir string) string {
	if startDir == "" {
		return ""
	}
	d := filepath.Clean(startDir)
	for {
		if hasFocusModuleLayout(d) {
			return d
		}
		nested := filepath.Join(d, "apps", "focus")
		if hasFocusModuleLayout(nested) {
			return nested
		}
		parent := filepath.Dir(d)
		if parent == d {
			break
		}
		d = parent
	}
	return ""
}

func hasFocusModuleLayout(dir string) bool {
	gm, err := os.Stat(filepath.Join(dir, "go.mod"))
	if err != nil || gm.IsDir() {
		return false
	}
	mcpmain, err := os.Stat(filepath.Join(dir, "cmd", "focus-mcp", "main.go"))
	if err != nil || mcpmain.IsDir() {
		return false
	}
	return true
}
