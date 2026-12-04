package workspace_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mdwitr0/kb/internal/config"
	"github.com/mdwitr0/kb/internal/enum"
	kberrors "github.com/mdwitr0/kb/internal/errors"
	"github.com/mdwitr0/kb/internal/workspace"
)

func TestInspectForGrill_ExistingDomainDriftAndSignals(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()

	// Initialize git repository for real code-drift commit detection
	runGit(t, root, "init")
	runGit(t, root, "config", "user.name", "Test")
	runGit(t, root, "config", "user.email", "test@example.com")

	_, err := workspace.Init(root, workspace.InitOptions{
		ProjectName: "fintech",
		Language:    enum.LangRU,
		Now:         time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC),
	})
	require.NoError(t, err)

	cfg, err := config.Load(root)
	require.NoError(t, err)
	cfg.Domains = append(cfg.Domains, config.DomainConfig{
		ID:       "billing",
		Title:    "Биллинг и выплаты",
		Triggers: []string{"billing", "pay", "комиссия"},
	})
	cfg.Synonyms = append(cfg.Synonyms, []string{"payments", "оплаты", "эквайринг"})
	require.NoError(t, config.Save(root, cfg))

	// Create billing service code + local README + unit test file (test file must be excluded from CodeFiles)
	svcDir := filepath.Join(root, "services", "billing")
	require.NoError(t, os.MkdirAll(svcDir, 0o755))
	payGo := filepath.Join(svcDir, "pay.go")
	require.NoError(t, os.WriteFile(payGo, []byte("package billing\n\nfunc Charge() int { return 5 }\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(svcDir, "pay_test.go"), []byte("package billing\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(svcDir, "README.md"), []byte("# Старое описание биллинга\n\nКомиссия 3%.\n"), 0o644))

	specContent := `---
title: "Биллинг и комиссии"
domain: "billing"
kind: spec
status: active
triggers: ["billing", "комиссия"]
anchors:
  - "services/billing/pay.go#Charge"
verified_at: 2026-11-01
---

# Биллинг и комиссии

Комиссия при выводе 3%.
`
	require.NoError(t, os.WriteFile(filepath.Join(root, "kb", "specs", "billing.md"), []byte(specContent), 0o644))

	// Commit code on 2026-12-03 (> verified_at 2026-11-01) so code-drift fires with a real commit log
	runGitEnv(t, root, []string{
		"GIT_AUTHOR_DATE=2026-12-03T12:00:00Z",
		"GIT_COMMITTER_DATE=2026-12-03T12:00:00Z",
	}, "add", "-A")
	runGitEnv(t, root, []string{
		"GIT_AUTHOR_DATE=2026-12-03T12:00:00Z",
		"GIT_COMMITTER_DATE=2026-12-03T12:00:00Z",
	}, "commit", "-m", "feat(billing): raise withdrawal fee to 5 percent")

	// Add an inbox note and an open delta spec for billing
	_, err = workspace.AppendNote(root, cfg, "billing", "шлюз возвращает 409 при повторе tx_id", time.Date(2026, 12, 3, 15, 0, 0, 0, time.UTC))
	require.NoError(t, err)
	_, err = workspace.CreateChange(root, cfg, "fix-webhook-retry", "billing", "Ретраи вебхука", time.Date(2026, 12, 3, 16, 0, 0, 0, time.UTC))
	require.NoError(t, err)

	// B1: Inspect existing domain 'billing'
	audit, err := workspace.InspectForGrill(ctx, root, cfg, workspace.GrillOptions{
		StartDir: root,
		Target:   "billing",
	})
	require.NoError(t, err)
	assert.Equal(t, "billing", audit.MatchedDomain)
	assert.False(t, audit.IsNewDomain)
	assert.Equal(t, []string{"services/billing"}, audit.FocusPaths)
	assert.Equal(t, []string{"services/billing/pay.go"}, audit.CodeFiles)
	require.Len(t, audit.LocalDocs, 1)
	assert.Equal(t, "services/billing/README.md", audit.LocalDocs[0].RelPath)
	require.NotEmpty(t, audit.DriftFindings)
	assert.Equal(t, "code-drift", audit.DriftFindings[0].Code)
	require.NotEmpty(t, audit.DriftLogs)
	assert.Contains(t, audit.DriftLogs[0].Commits[0], "raise withdrawal fee to 5 percent")
	require.Len(t, audit.InboxMatches, 1)
	assert.Contains(t, audit.InboxMatches[0], "409")
	assert.Equal(t, []string{"changes/fix-webhook-retry/delta.md"}, audit.ActiveDeltas)
	assert.Greater(t, audit.EstimatedReadTokens(), 2000)

	promptRU := workspace.RenderGrillPrompt(cfg, audit, time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC))
	assert.Contains(t, promptRU, "code-drift")
	assert.Contains(t, promptRU, "raise withdrawal fee to 5 percent")
	assert.Contains(t, promptRU, "changes/fix-webhook-retry/delta.md")
	assert.Contains(t, promptRU, "kb/specs/billing.md")
	assert.Contains(t, promptRU, "verified_at: 2026-12-04")
	assert.Contains(t, promptRU, "kb change new")

	// Also verify English prompt rendering
	enCfg := cfg
	enCfg.Language = enum.LangEN
	promptEN := workspace.RenderGrillPrompt(enCfg, audit, time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC))
	assert.Contains(t, promptEN, "Mandatory Grill Protocol")
	assert.Contains(t, promptEN, "Three-Bucket Resolution")
	assert.Contains(t, promptEN, "services/billing/pay.go")

	// B2: Nested StartDir auto-scopes when no explicit target is passed, and traversal outside root is rejected
	nestedAudit, err := workspace.InspectForGrill(ctx, root, cfg, workspace.GrillOptions{
		StartDir: svcDir,
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"services/billing"}, nestedAudit.FocusPaths)

	_, err = workspace.InspectForGrill(ctx, root, cfg, workspace.GrillOptions{
		StartDir: root,
		Paths:    []string{"../../outside"},
	})
	assert.ErrorIs(t, err, kberrors.ErrInvalidArguments)

	_, err = workspace.InspectForGrill(ctx, root, cfg, workspace.GrillOptions{
		StartDir: root,
		DomainID: "nonexistent",
	})
	assert.ErrorIs(t, err, kberrors.ErrDomainNotFound)

	// B3: New topic via Russian synonym ("оплаты" -> expands via synonyms to "payments" and discovers services/payments)
	paySvc := filepath.Join(root, "services", "payments")
	require.NoError(t, os.MkdirAll(paySvc, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(paySvc, "gateway.go"), []byte("package payments\n"), 0o644))

	newAudit, err := workspace.InspectForGrill(ctx, root, cfg, workspace.GrillOptions{
		StartDir: root,
		Target:   "оплаты",
	})
	require.NoError(t, err)
	assert.True(t, newAudit.IsNewDomain)
	assert.Equal(t, "payments", newAudit.SuggestedSlug)
	assert.Contains(t, newAudit.FocusPaths, "services/payments")
	assert.Contains(t, newAudit.CodeFiles, "services/payments/gateway.go")

	// Explicit --path pins FocusPaths strictly without pulling in sibling anchors
	pinnedAudit, err := workspace.InspectForGrill(ctx, root, cfg, workspace.GrillOptions{
		StartDir: root,
		DomainID: "billing",
		Paths:    []string{"services/payments"},
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"services/payments"}, pinnedAudit.FocusPaths)
	assert.Equal(t, []string{"services/payments/gateway.go"}, pinnedAudit.CodeFiles)
}
