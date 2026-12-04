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

func TestInspectPathContext_IsolationDriftAndUncovered(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()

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
	cfg.Domains = append(cfg.Domains,
		config.DomainConfig{ID: "billing", Title: "Биллинг и выплаты", Triggers: []string{"billing", "выплаты"}},
		config.DomainConfig{ID: "ads", Title: "Рекламный движок", Triggers: []string{"ads", "vast"}},
	)
	require.NoError(t, config.Save(root, cfg))

	// Create two sibling services: services/billing (with subpkg) and services/ads, plus an uncovered services/legacy
	billingSub := filepath.Join(root, "services", "billing", "subpkg")
	require.NoError(t, os.MkdirAll(billingSub, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "services", "billing", "pay.go"), []byte("package billing\n\nfunc Charge() int { return 5 }\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(billingSub, "calc.go"), []byte("package subpkg\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "services", "billing", "README.md"), []byte("# Локальная дока биллинга\n"), 0o644))

	adsDir := filepath.Join(root, "services", "ads")
	require.NoError(t, os.MkdirAll(adsDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(adsDir, "vast.go"), []byte("package ads\n\nfunc ServeVAST() {}\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(adsDir, "README.md"), []byte("# Локальная дока рекламы\n"), 0o644))

	legacyDir := filepath.Join(root, "services", "legacy")
	require.NoError(t, os.MkdirAll(legacyDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(legacyDir, "old.go"), []byte("package legacy\n"), 0o644))

	billingSpec := `---
title: "Биллинг и комиссии"
domain: "billing"
kind: spec
status: active
triggers: ["billing"]
anchors:
  - "services/billing"
  - "services/billing/pay.go#Charge"
verified_at: 2026-11-01
---

# Биллинг и комиссии

Комиссия при выводе 3%.
`
	adsSpec := `---
title: "Реклама и VAST"
domain: "ads"
kind: spec
status: active
triggers: ["ads"]
anchors:
  - "services/ads"
verified_at: 2026-11-01
---

# Реклама и VAST

Таймаут 2 с.
`
	require.NoError(t, os.WriteFile(filepath.Join(root, "kb", "specs", "billing.md"), []byte(billingSpec), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "kb", "specs", "ads.md"), []byte(adsSpec), 0o644))

	// Commit BOTH services on 2026-12-03 (> verified_at 2026-11-01) so BOTH have code-drift in git
	runGitEnv(t, root, []string{
		"GIT_AUTHOR_DATE=2026-12-03T12:00:00Z",
		"GIT_COMMITTER_DATE=2026-12-03T12:00:00Z",
	}, "add", "-A")
	runGitEnv(t, root, []string{
		"GIT_AUTHOR_DATE=2026-12-03T12:00:00Z",
		"GIT_COMMITTER_DATE=2026-12-03T12:00:00Z",
	}, "commit", "-m", "feat: update billing fee and ads timeout")

	_, err = workspace.AppendNote(root, cfg, "billing", "шлюз возвращает 409 при повторе tx_id", time.Date(2026, 12, 3, 15, 0, 0, 0, time.UTC))
	require.NoError(t, err)
	_, err = workspace.AppendNote(root, cfg, "ads", "пустой VAST считается nobanner", time.Date(2026, 12, 3, 15, 5, 0, 0, time.UTC))
	require.NoError(t, err)
	_, err = workspace.CreateChange(root, cfg, "fix-webhook-retry", "billing", "Ретраи вебхука", time.Date(2026, 12, 3, 16, 0, 0, 0, time.UTC))
	require.NoError(t, err)
	_, err = workspace.CreateChange(root, cfg, "ads-vast-timeout", "ads", "Таймаут VAST", time.Date(2026, 12, 3, 16, 5, 0, 0, time.UTC))
	require.NoError(t, err)

	// C1: InspectPathContext on services/billing MUST isolate strictly to billing (zero ads specs/notes/deltas/docs!)
	rep, err := workspace.InspectPathContext(ctx, root, cfg, workspace.ContextOptions{
		StartDir: root,
		Paths:    []string{"services/billing"},
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"services/billing"}, rep.TargetPaths)
	assert.Empty(t, rep.Uncovered)
	assert.Equal(t, []string{"billing"}, rep.MatchedDomain)
	require.Len(t, rep.CanonDocs, 1)
	assert.Equal(t, "kb/specs/billing.md", rep.CanonDocs[0].RelPath)
	require.NotEmpty(t, rep.DriftFindings)
	assert.NotEmpty(t, rep.DriftLogs)
	assert.Contains(t, rep.DriftLogs[0].Commits[0], "update billing fee")
	assert.Len(t, rep.InboxNotes, 1)
	assert.Contains(t, rep.InboxNotes[0], "409")
	assert.Equal(t, []string{"changes/fix-webhook-retry/delta.md"}, rep.ActiveDeltas)
	require.Len(t, rep.LocalDocs, 1)
	assert.Equal(t, "services/billing/README.md", rep.LocalDocs[0].RelPath)

	renderedRU := workspace.FormatPathContext(rep, true)
	assert.Contains(t, renderedRU, "kb/specs/billing.md")
	assert.NotContains(t, renderedRU, "kb/specs/ads.md")
	assert.NotContains(t, renderedRU, "ads-vast-timeout")

	renderedEN := workspace.FormatPathContext(rep, false)
	assert.Contains(t, renderedEN, "# kb Context for `services/billing`")
	assert.Contains(t, renderedEN, "Code drift & anchor issues")

	// C2: Child path inside anchored parent + auto-StartDir + uncovered path
	subRep, err := workspace.InspectPathContext(ctx, root, cfg, workspace.ContextOptions{
		StartDir: billingSub,
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"services/billing/subpkg"}, subRep.TargetPaths)
	assert.Empty(t, subRep.Uncovered)
	require.Len(t, subRep.CanonDocs, 1)
	assert.Equal(t, "kb/specs/billing.md", subRep.CanonDocs[0].RelPath)

	uncovRep, err := workspace.InspectPathContext(ctx, root, cfg, workspace.ContextOptions{
		StartDir: root,
		Paths:    []string{"services/legacy"},
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"services/legacy"}, uncovRep.Uncovered)
	assert.Empty(t, uncovRep.CanonDocs)
	assert.Contains(t, workspace.FormatPathContext(uncovRep, true), "НЕ ПОКРЫТ")

	// C3: Error cases (missing args at root, missing path, path traversal)
	_, err = workspace.InspectPathContext(ctx, root, cfg, workspace.ContextOptions{StartDir: root})
	assert.ErrorIs(t, err, kberrors.ErrInvalidArguments)

	_, err = workspace.InspectPathContext(ctx, root, cfg, workspace.ContextOptions{StartDir: root, Paths: []string{"services/missing"}})
	assert.ErrorIs(t, err, kberrors.ErrInvalidArguments)

	_, err = workspace.InspectPathContext(ctx, root, cfg, workspace.ContextOptions{StartDir: root, Paths: []string{"../../outside"}})
	assert.ErrorIs(t, err, kberrors.ErrInvalidArguments)

	// G1: Lightweight natural-language Grill (zero source file dumps, instructs agent to call kb context <path>)
	grillAudit, err := workspace.InspectForGrill(ctx, root, cfg, workspace.GrillOptions{
		StartDir: root,
		Target:   "мой биллинг и комиссии",
	})
	require.NoError(t, err)
	assert.Nil(t, grillAudit.PinnedContext)
	grillPrompt := workspace.RenderGrillPrompt(cfg, grillAudit, time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC))
	assert.Contains(t, grillPrompt, "мой биллинг и комиссии")
	assert.Contains(t, grillPrompt, "kb context")
	assert.NotContains(t, grillPrompt, "vast.go")
	assert.Less(t, len([]rune(grillPrompt)), 5500)

	// G2: Explicit --path on Grill embeds FormatPathContext immediately
	pinnedGrill, err := workspace.InspectForGrill(ctx, root, cfg, workspace.GrillOptions{
		StartDir: root,
		Target:   "биллинг",
		Paths:    []string{"services/billing"},
	})
	require.NoError(t, err)
	require.NotNil(t, pinnedGrill.PinnedContext)
	pinnedPrompt := workspace.RenderGrillPrompt(cfg, pinnedGrill, time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC))
	assert.Contains(t, pinnedPrompt, "# Контекст kb для `services/billing`")
	assert.NotContains(t, pinnedPrompt, "kb/specs/ads.md")
}
