package setup_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mdwitr0/kb/internal/config"
	"github.com/mdwitr0/kb/internal/enum"
	kberrors "github.com/mdwitr0/kb/internal/errors"
	"github.com/mdwitr0/kb/internal/i18n"
	"github.com/mdwitr0/kb/internal/setup"
)

func TestInstallIdempotentAndLanguageSwitch(t *testing.T) {
	home := t.TempDir()
	binDir := filepath.Join(home, ".local", "bin")

	fakeBin := filepath.Join(t.TempDir(), "kb-src")
	require.NoError(t, os.WriteFile(fakeBin, []byte("#!/bin/sh\necho kb\n"), 0o755))

	// Pre-populate Codex AGENTS.md with custom user instructions that must be preserved
	codexDir := filepath.Join(home, ".codex")
	require.NoError(t, os.MkdirAll(codexDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(codexDir, "AGENTS.md"), []byte("# My Custom Rules\n\n- Keep things simple.\n"), 0o644))

	optsEN := setup.Options{
		HomeDir:       home,
		BinDir:        binDir,
		SourceBinPath: fakeBin,
		InstallBinary: true,
		Language:      enum.LangEN,
		Agents:        enum.AllAgentTargets(),
		PathEnv:       "/usr/bin:" + binDir,
	}

	res1, err := setup.Install(optsEN)
	require.NoError(t, err)
	assert.True(t, res1.BinInPath)
	assert.FileExists(t, filepath.Join(binDir, "kb"))

	codexAfter1, err := os.ReadFile(filepath.Join(codexDir, "AGENTS.md"))
	require.NoError(t, err)
	assert.Contains(t, string(codexAfter1), "# My Custom Rules")
	assert.Contains(t, strings.ToLower(string(codexAfter1)), "single source of truth")

	// Second run in EN must produce byte-identical AGENTS.md
	_, err = setup.Install(optsEN)
	require.NoError(t, err)
	codexAfter2, err := os.ReadFile(filepath.Join(codexDir, "AGENTS.md"))
	require.NoError(t, err)
	assert.Equal(t, string(codexAfter1), string(codexAfter2))

	// Switch to RU -> replaces Codex block and AGY always_on rule cleanly in Russian
	optsRU := optsEN
	optsRU.Language = enum.LangRU
	_, err = setup.Install(optsRU)
	require.NoError(t, err)

	codexRU, err := os.ReadFile(filepath.Join(codexDir, "AGENTS.md"))
	require.NoError(t, err)
	assert.Contains(t, string(codexRU), "# My Custom Rules")
	assert.Contains(t, string(codexRU), "единственный источник истины")
	assert.NotContains(t, strings.ToLower(string(codexRU)), "single source of truth")

	agyRule, err := os.ReadFile(filepath.Join(home, ".gemini", "config", "rules", "kb.md"))
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(string(agyRule), "---\ntrigger: always_on\n---\n"))
	assert.Contains(t, string(agyRule), "Проектная память")

	ocAgents, err := os.ReadFile(filepath.Join(home, ".config", "opencode", "AGENTS.md"))
	require.NoError(t, err)
	assert.Contains(t, string(ocAgents), "единственный источник истины")
	assert.FileExists(t, filepath.Join(home, ".config", "opencode", "skills", "kb", "SKILL.md"))
	assert.FileExists(t, filepath.Join(home, ".config", "opencode", "commands", "kb-onboard.md"))

	piSys, err := os.ReadFile(filepath.Join(home, ".pi", "agent", "APPEND_SYSTEM.md"))
	require.NoError(t, err)
	assert.Contains(t, string(piSys), "единственный источник истины")
	assert.FileExists(t, filepath.Join(home, ".pi", "agent", "skills", "kb", "SKILL.md"))
	assert.FileExists(t, filepath.Join(home, ".pi", "agent", "prompts", "kb-onboard.md"))
}

func TestWizardInteractiveKeystrokesAndCancel(t *testing.T) {
	home := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(home, ".claude"), 0o755))

	fakeBin := filepath.Join(t.TempDir(), "kb-src")
	require.NoError(t, os.WriteFile(fakeBin, []byte("bin"), 0o755))
	binDir := filepath.Join(home, ".local", "bin")

	projDir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(projDir, ".git"), 0o755))

	// Keystrokes:
	// 1. Language: Down arrow (\x1b[B) -> selects Русский (ru), Enter (\r)
	// 2. Agents: starts completely UNCHECKED -> Enter (warns empty!) -> Space (checks Claude) -> Enter
	// 3. Binary install confirm (default Да): Enter
	// 4. Init project confirm (default Нет!): 'н' = physical 'Y' key on Russian layout -> MUST mean Yes (Да)!
	keys := "\x1b[B\r" + "\r \r" + "\r" + "н"
	var out bytes.Buffer

	res, err := setup.RunWizard(strings.NewReader(keys), &out, setup.WizardInput{
		HomeDir:        home,
		BinDir:         binDir,
		SourceBinPath:  fakeBin,
		ProjectDir:     projDir,
		PathEnv:        "/usr/bin",
		InteractiveIO:  true,
		NonInteractive: false,
	})
	require.NoError(t, err)
	assert.False(t, res.BinInPath)
	assert.Contains(t, out.String(), "Выбери хотя бы одну среду")
	assert.Contains(t, out.String(), "Готово!")
	assert.FileExists(t, filepath.Join(projDir, "kb.yaml"), "pressing 'н' (physical Y on RU layout) must confirm Yes, not No")

	claudeSkill, err := os.ReadFile(filepath.Join(home, ".claude", "skills", "kb", "SKILL.md"))
	require.NoError(t, err)
	assert.Contains(t, string(claudeSkill), "Память проекта")
	assert.FileExists(t, filepath.Join(home, ".claude", "commands", "kb-onboard.md"))
	assert.FileExists(t, filepath.Join(home, ".claude", "commands", "kb-grill.md"))

	// Ctrl+C (\x03) cancels cleanly with ErrCanceled
	var cancelOut bytes.Buffer
	_, cancelErr := setup.RunWizard(strings.NewReader("\x03"), &cancelOut, setup.WizardInput{
		HomeDir:        home,
		InteractiveIO:  true,
		NonInteractive: false,
	})
	assert.ErrorIs(t, cancelErr, kberrors.ErrCanceled)

	// SelectOnboardAction selects second item (Codex) via Down + Enter, and last item (PrintOnly)
	var selOut bytes.Buffer
	choice1, selErr := setup.SelectOnboardAction(strings.NewReader("\x1b[B\r"), &selOut, enum.LangEN, []enum.AgentTarget{enum.AgentClaude, enum.AgentCodex, enum.AgentAGY})
	require.NoError(t, selErr)
	assert.Equal(t, enum.AgentCodex, choice1.Agent)
	assert.False(t, choice1.PrintOnly)

	choice2, selErr2 := setup.SelectOnboardAction(strings.NewReader("\r"), &selOut, enum.LangRU, nil)
	require.NoError(t, selErr2)
	assert.True(t, choice2.PrintOnly)

	// RunOnboardWizard: default docs-first (Enter) -> Claude (Enter) -> sonnet (Enter) -> scoped perms (Enter) -> confirm Yes (Enter)
	var wizOut bytes.Buffer
	plan, wizErr := setup.RunOnboardWizard(strings.NewReader("\r\r\r\r\r"), &wizOut, setup.OnboardWizardOpts{
		Language:      enum.LangRU,
		AvailableCLIs: []enum.AgentTarget{enum.AgentClaude, enum.AgentCodex},
		DocCount:      12,
		SubCount:      4,
		TotalBytes:    48000,
		EstTokens:     14000,
	})
	require.NoError(t, wizErr)
	assert.Equal(t, enum.OnboardDocs, plan.Mode)
	assert.Equal(t, enum.PermScoped, plan.Perms)
	assert.Equal(t, enum.AgentClaude, plan.Agent)
	assert.Equal(t, "sonnet", plan.Model)
	assert.Equal(t, "medium", plan.Effort)
	assert.Contains(t, wizOut.String(), "Оценка объёма:")

	// Selecting second permission option (\x1b[B\r) sets PermYolo
	yoloPlan, yoloErr := setup.RunOnboardWizard(strings.NewReader("\r\r\r\x1b[B\r\r"), &wizOut, setup.OnboardWizardOpts{
		Language:      enum.LangEN,
		AvailableCLIs: []enum.AgentTarget{enum.AgentClaude},
		DocCount:      3,
		TotalBytes:    5000,
		EstTokens:     1500,
	})
	require.NoError(t, yoloErr)
	assert.Equal(t, enum.PermYolo, yoloPlan.Perms)

	// Declining final confirmation via 'т' (physical N on Russian layout) or arrow toggle (\x1b[C\r) aborts safely
	_, declineErr := setup.RunOnboardWizard(strings.NewReader("\r\r\r\rт"), &wizOut, setup.OnboardWizardOpts{
		Language:      enum.LangRU,
		AvailableCLIs: []enum.AgentTarget{enum.AgentClaude},
		DocCount:      5,
		TotalBytes:    10000,
		EstTokens:     3000,
	})
	assert.ErrorIs(t, declineErr, kberrors.ErrCanceled)

	_, arrowDeclineErr := setup.RunOnboardWizard(strings.NewReader("\r\r\r\r\x1b[C\r"), &wizOut, setup.OnboardWizardOpts{
		Language:      enum.LangEN,
		AvailableCLIs: []enum.AgentTarget{enum.AgentClaude},
		DocCount:      5,
		TotalBytes:    10000,
		EstTokens:     3000,
	})
	assert.ErrorIs(t, arrowDeclineErr, kberrors.ErrCanceled)

	// SelectGrillTarget & RunGrillWizard (Russian layout 'н' = confirm, 'й' = cancel)
	domains, err := config.Load(projDir)
	require.NoError(t, err)
	gt, gtErr := setup.SelectGrillTarget(strings.NewReader("\r"), &wizOut, enum.LangRU, domains.Domains)
	require.NoError(t, gtErr)
	assert.Equal(t, domains.Domains[0].ID, gt.DomainID)

	gtCustom, gtCustomErr := setup.SelectGrillTarget(strings.NewReader("\x1b[B\rservices/billing\r"), &wizOut, enum.LangEN, domains.Domains[:1])
	require.NoError(t, gtCustomErr)
	assert.Equal(t, "services/billing", gtCustom.Custom)

	gPlan, gErr := setup.RunGrillWizard(strings.NewReader("\r\r\rн"), &wizOut, setup.GrillWizardOpts{
		Language:      enum.LangRU,
		TargetLabel:   "billing",
		AvailableCLIs: []enum.AgentTarget{enum.AgentClaude},
		CanonCount:    1,
		CodeCount:     6,
		DriftCount:    1,
		CodeBytes:     18000,
		EstTokens:     7000,
	})
	require.NoError(t, gErr)
	assert.Equal(t, enum.AgentClaude, gPlan.Agent)
	assert.Equal(t, enum.PermScoped, gPlan.Perms)
	assert.Equal(t, "sonnet", gPlan.Model)

	_, gCancelErr := setup.RunGrillWizard(strings.NewReader("й"), &wizOut, setup.GrillWizardOpts{
		Language:      enum.LangRU,
		TargetLabel:   "billing",
		AvailableCLIs: []enum.AgentTarget{enum.AgentClaude},
	})
	assert.ErrorIs(t, gCancelErr, kberrors.ErrCanceled)
}

func TestTopLevelAssetsMatchEmbeddedEnglishCanon(t *testing.T) {
	repoRoot := filepath.Join("..", "..")
	topSkill, err := os.ReadFile(filepath.Join(repoRoot, "skills", "kb", "SKILL.md"))
	require.NoError(t, err)
	embSkill, err := i18n.SkillMarkdown(enum.LangEN)
	require.NoError(t, err)
	assert.Equal(t, embSkill, string(topSkill))

	topRule, err := os.ReadFile(filepath.Join(repoRoot, "rules", "kb.md"))
	require.NoError(t, err)
	embRule, err := i18n.RuleMarkdown(enum.LangEN)
	require.NoError(t, err)
	assert.Equal(t, embRule, string(topRule))
}
