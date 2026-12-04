package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mdwitr0/kb/internal/enum"
)

func TestFullCLILifecycle(t *testing.T) {
	root := t.TempDir()
	ctx := context.Background()

	// 0. Version flag & subcommand
	code, out, errOut := execCLI(ctx, "--version")
	require.Equal(t, 0, code, errOut)
	assert.Contains(t, out, "kb ")

	// 1. Init project
	code, out, errOut = execCLI(ctx, "init", "--dir", root, "--name", "acme")
	require.Equal(t, 0, code, errOut)
	assert.Contains(t, out, "kb initialized")

	// 2. Check passes right after init
	code, out, errOut = execCLI(ctx, "check", "--dir", root, "--strict")
	require.Equal(t, 0, code, errOut)
	assert.Contains(t, out, "OK kb check")

	// 3. Create delta spec
	code, _, errOut = execCLI(ctx, "change", "new", "vault-rotation", "--domain", "platform", "--title", "Vault Rotation", "--dir", root)
	require.Equal(t, 0, code, errOut)
	deltaPath := filepath.Join(root, "changes", "vault-rotation", "delta.md")
	assert.FileExists(t, deltaPath)

	// 4. Attempting sync before filling delta fails with ErrDeltaIncomplete
	code, _, errOut = execCLI(ctx, "change", "sync", "vault-rotation", "--dir", root)
	assert.Equal(t, 1, code)
	assert.Contains(t, errOut, "ADDED, MODIFIED, or REMOVED")

	// 5. Fill delta, set spec verified_at to older date -> fails with ErrSpecNotUpdated
	deltaFilled := strings.Replace(readFile(t, deltaPath), "## ADDED\n\n- ", "## ADDED\n\n- Ротация токенов раз в сутки.", 1)
	require.NoError(t, os.WriteFile(deltaPath, []byte(deltaFilled), 0o644))

	specPath := filepath.Join(root, "kb", "specs", "platform.md")
	oldSpec := strings.Replace(readFile(t, specPath), time.Now().Format(time.DateOnly), "2025-01-01", 1)
	require.NoError(t, os.WriteFile(specPath, []byte(oldSpec), 0o644))

	code, _, errOut = execCLI(ctx, "change", "sync", "vault-rotation", "--dir", root)
	assert.Equal(t, 1, code)
	assert.Contains(t, errOut, "verified_at")

	// 6. Fold delta into spec and update verified_at -> sync succeeds and archives delta
	updatedSpec := strings.Replace(oldSpec, "2025-01-01", time.Now().Format(time.DateOnly), 1) + "\n## Ротация\n\nРотация токенов раз в сутки.\n"
	require.NoError(t, os.WriteFile(specPath, []byte(updatedSpec), 0o644))

	code, out, errOut = execCLI(ctx, "change", "sync", "vault-rotation", "--dir", root)
	require.Equal(t, 0, code, errOut)
	assert.Contains(t, out, "archived change")

	// 7. Find query with trailing flags and --archive
	code, out, errOut = execCLI(ctx, "find", "ротация токенов", "--domain", "platform", "--limit", "5", "--dir", root)
	require.Equal(t, 0, code, errOut)
	assert.Contains(t, out, "kb/specs/platform.md")

	code, out, errOut = execCLI(ctx, "find", "ADDED", "--archive", "--dir", root)
	require.Equal(t, 0, code, errOut)
	assert.Contains(t, out, "archive/features/")

	// 8. Double-dash separator preserves leading hyphen arguments (e.g., negative IDs "-10")
	code, _, errOut = execCLI(ctx, "note", "--domain", "platform", "--dir", root, "--", "-10 special order id")
	require.Equal(t, 0, code, errOut)

	// 8b. Non-interactive setup command with --init-project prints onboarding instructions and installs /kb-onboard
	fakeHome := t.TempDir()
	setupProj := t.TempDir()
	code, out, errOut = execCLI(ctx, "setup", "--yes", "--lang", "ru", "--agents", "claude,agy", "--home", fakeHome, "--no-bin", "--init-project", "--dir", setupProj)
	require.Equal(t, 0, code, errOut)
	assert.Contains(t, out, "Готово!")
	assert.Contains(t, out, "kb onboard")
	assert.Contains(t, out, "kb onboard --prompt")
	assert.FileExists(t, filepath.Join(fakeHome, ".claude", "rules", "kb.md"))
	assert.FileExists(t, filepath.Join(fakeHome, ".claude", "commands", "kb-onboard.md"))
	assert.FileExists(t, filepath.Join(fakeHome, ".claude", "commands", "kb-grill.md"))
	assert.FileExists(t, filepath.Join(fakeHome, ".gemini", "config", "rules", "kb.md"))

	// 8c. Init with --lang ru creates Russian index header, and kb onboard --prompt discovers existing docs & dated reports
	ruRoot := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(ruRoot, "ARCHITECTURE.md"), []byte("# Архитектура сети\n\nОписание.\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(ruRoot, "outage-2026-10-15.md"), []byte("# Разбор сбоя\n"), 0o644))
	code, out, errOut = execCLI(ctx, "init", "--dir", ruRoot, "--name", "ru-proj", "--lang", "ru")
	require.Equal(t, 0, code, errOut)
	assert.Contains(t, out, "kb onboard")
	assert.Contains(t, readFile(t, filepath.Join(ruRoot, "kb", "INDEX.md")), "Индекс памяти проекта")

	code, out, errOut = execCLI(ctx, "onboard", "--prompt", "--dir", ruRoot)
	require.Equal(t, 0, code, errOut)
	assert.Contains(t, out, "ARCHITECTURE.md")
	assert.Contains(t, out, "Архитектура сети")
	assert.Contains(t, out, "outage-2026-10-15.md")
	assert.Contains(t, out, "kb check --strict")

	// 8d. English onboard prompt + nested subproject discovery + buildAgentCommand coverage
	enRoot := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(enRoot, "README.md"), []byte("# Core Gateway\n"), 0o644))
	nestedSub := filepath.Join(enRoot, "services", "auth")
	require.NoError(t, os.MkdirAll(filepath.Join(nestedSub, ".git"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(nestedSub, "README.md"), []byte("# Auth Service\n"), 0o644))
	code, _, errOut = execCLI(ctx, "init", "--dir", enRoot, "--name", "en-proj", "--lang", "en")
	require.Equal(t, 0, code, errOut)
	code, out, errOut = execCLI(ctx, "onboard", "--prompt", "--dir", enRoot)
	require.Equal(t, 0, code, errOut)
	assert.Contains(t, out, "Discovered Repository Inventory")
	assert.Contains(t, out, "DOCS-FIRST TOKEN-SAFE MODE")
	assert.Contains(t, out, "services/auth")

	code, out, errOut = execCLI(ctx, "onboard", "--prompt", "--mode", "deep", "--dir", enRoot)
	require.Equal(t, 0, code, errOut)
	assert.Contains(t, out, "DEEP AUDIT MODE")

	// Grill prompt CLI + deterministic kb context CLI
	code, out, errOut = execCLI(ctx, "grill", "--prompt", "auth tokens and login", "--dir", enRoot)
	require.Equal(t, 0, code, errOut)
	assert.Contains(t, out, "Mandatory Grill Protocol")
	assert.Contains(t, out, "kb context")

	code, out, errOut = execCLI(ctx, "context", "services/auth", "--dir", enRoot)
	require.Equal(t, 0, code, errOut)
	assert.Contains(t, out, "# kb Context for `services/auth`")
	assert.Contains(t, out, "UNCOVERED")

	code, _, errOut = execCLI(ctx, "grill", "--yolo", "--permissions", "scoped", "--dir", enRoot)
	assert.Equal(t, 2, code)
	assert.Contains(t, errOut, "cannot be used together")

	code, _, _ = execCLI(ctx, "context", "../../outside", "--dir", enRoot)
	assert.Equal(t, 1, code)

	// Cross-language query on 'en' project hints to retry in English instead of --archive
	code, out, errOut = execCLI(ctx, "find", "блокировка файла", "--dir", enRoot)
	require.Equal(t, 0, code, errOut)
	assert.Contains(t, out, "canon language in kb.yaml is 'en'")

	bin, cargs, berr := buildAgentCommand(enum.AgentAGY, "hello", "gemini-4-hydrogen-low", "low", enum.PermScoped, false)
	require.NoError(t, berr)
	assert.Equal(t, "agy", bin)
	assert.Equal(t, []string{"--model", "gemini-4-hydrogen-low", "--effort", "low", "--mode", "accept-edits", "-i", "hello"}, cargs)

	bin2, cargs2, berr2 := buildAgentCommand(enum.AgentClaude, "hello", "sonnet", "medium", enum.PermScoped, true)
	require.NoError(t, berr2)
	assert.Equal(t, "claude", bin2)
	assert.Equal(t, []string{"--model", "sonnet", "--effort", "medium", "--permission-mode", "acceptEdits", "--allowedTools", claudeScopedTools, "-p", "hello"}, cargs2)

	binYolo, argsYolo, errYolo := buildAgentCommand(enum.AgentClaude, "hello", "sonnet", "", enum.PermYolo, false)
	require.NoError(t, errYolo)
	assert.Equal(t, "claude", binYolo)
	assert.Equal(t, []string{"--model", "sonnet", "--dangerously-skip-permissions", "hello"}, argsYolo)

	binCodex, argsCodex, errCodex := buildAgentCommand(enum.AgentCodex, "hello", "", "", enum.PermScoped, false)
	require.NoError(t, errCodex)
	assert.Equal(t, "codex", binCodex)
	assert.Equal(t, []string{"-s", "workspace-write", "--approve-for-me", "hello"}, argsCodex)

	binOC, argsOC, errOC := buildAgentCommand(enum.AgentOpenCode, "hello", "openai/gpt-5.4-mini", "", enum.PermScoped, false)
	require.NoError(t, errOC)
	assert.Equal(t, "opencode", binOC)
	assert.Equal(t, []string{"--model", "openai/gpt-5.4-mini", "--auto", "--prompt", "hello"}, argsOC)

	binPi, argsPi, errPi := buildAgentCommand(enum.AgentPi, "hello", "*flash*", "", enum.PermPrompt, true)
	require.NoError(t, errPi)
	assert.Equal(t, "pi", binPi)
	assert.Equal(t, []string{"--model", "*flash*", "-p", "hello"}, argsPi)

	code, out, errOut = execCLI(ctx, "status", "--dir", root)
	require.Equal(t, 0, code, errOut)
	assert.Contains(t, out, "errors: 0")

	// 8e. kb stamp requires target or --all, and stamps specs cleanly
	code, _, errOut = execCLI(ctx, "stamp", "--dir", root)
	assert.Equal(t, 2, code)
	assert.Contains(t, errOut, "usage: kb stamp")

	code, out, errOut = execCLI(ctx, "stamp", "--all", "--dir", root)
	require.Equal(t, 0, code, errOut)
	assert.Contains(t, out, "stamped kb/specs/platform.md")

	// 9. Broken frontmatter causes `kb index` and `kb check` to return exit code 1
	badFile := filepath.Join(root, "kb", "decisions", "broken.md")
	require.NoError(t, os.WriteFile(badFile, []byte("---\ntitle: [broken\n"), 0o644))

	code, _, _ = execCLI(ctx, "index", "--dir", root)
	assert.Equal(t, 1, code)

	code, _, _ = execCLI(ctx, "check", "--dir", root)
	assert.Equal(t, 1, code)
}

func execCLI(ctx context.Context, args ...string) (int, string, string) {
	var stdout, stderr bytes.Buffer
	code := Run(ctx, args, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	require.NoError(t, err)
	return string(b)
}
