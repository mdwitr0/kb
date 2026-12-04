package workspace_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mdwitr0/kb/internal/config"
	"github.com/mdwitr0/kb/internal/enum"
	kberrors "github.com/mdwitr0/kb/internal/errors"
	"github.com/mdwitr0/kb/internal/workspace"
)

func TestInitIdempotentAndMirrorBackup(t *testing.T) {
	root := t.TempDir()
	runGit(t, root, "init", "-b", "main")
	require.NoError(t, os.WriteFile(filepath.Join(root, "CLAUDE.md"), []byte("# Master Rules\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte("# Diverged Old Agents File\n"), 0o644))

	fixedNow := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	res1, err := workspace.Init(root, workspace.InitOptions{
		ProjectName: "demo",
		SyncMirrors: true,
		InstallHook: true,
		Now:         fixedNow,
	})
	require.NoError(t, err)
	assert.True(t, res1.ConfigCreated)
	assert.True(t, res1.HookInstalled)
	assert.NotEmpty(t, res1.BackupDir)
	assert.FileExists(t, filepath.Join(res1.BackupDir, "AGENTS.md"))

	res2, err := workspace.Init(root, workspace.InitOptions{
		ProjectName: "demo",
		SyncMirrors: true,
		InstallHook: true,
		Now:         fixedNow.Add(time.Minute),
	})
	require.NoError(t, err)
	assert.False(t, res2.ConfigCreated)
	assert.Empty(t, res2.BackupDir)

	cfg, err := config.Load(root)
	require.NoError(t, err)
	rep := workspace.Check(context.Background(), root, cfg)
	assert.False(t, rep.HasErrors(true), "expected clean check after init, got: %+v", rep.Findings)
}

func TestCheckAnchorsNestedGitDriftAndFaultIsolation(t *testing.T) {
	root := t.TempDir()
	fixedNow := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

	_, err := workspace.Init(root, workspace.InitOptions{
		ProjectName: "monorepo",
		SyncMirrors: true,
		Now:         fixedNow,
	})
	require.NoError(t, err)

	subRepo := filepath.Join(root, "orders-api")
	require.NoError(t, os.MkdirAll(subRepo, 0o755))
	runGit(t, subRepo, "init", "-b", "main")
	runGit(t, subRepo, "config", "user.email", "dev@example.com")
	runGit(t, subRepo, "config", "user.name", "Dev")

	codeFile := filepath.Join(subRepo, "invoice.go")
	require.NoError(t, os.WriteFile(codeFile, []byte("package orders\n\nfunc BuildInvoiceHelper() {}\nfunc BuildInvoice() {}\n"), 0o644))
	runGit(t, subRepo, "add", "invoice.go")
	runGitEnv(t, subRepo, []string{
		"GIT_AUTHOR_DATE=2026-12-03T10:00:00Z",
		"GIT_COMMITTER_DATE=2026-12-03T10:00:00Z",
	}, "commit", "-m", "update invoice")

	cfg, err := config.Load(root)
	require.NoError(t, err)
	cfg.Domains = append(cfg.Domains, config.DomainConfig{
		ID:       "orders",
		Title:    "Orders",
		Triggers: []string{"заказы", "orders-api"},
	})
	cfg.ExtraCanon = []config.ExtraCanon{
		{
			Glob:             ".agents/skills/*-conventions/SKILL.md",
			Kind:             enum.KindRunbook,
			DomainFromParent: true,
			StripSuffix:      "-conventions",
		},
	}
	cfg.IgnoreGlobs = []string{"docs/ignored-*.md"}
	cfg.Budgets.InboxMaxLines = 1
	require.NoError(t, config.Save(root, cfg))

	// ExtraCanon skill with DomainFromParent + StripSuffix
	skillDir := filepath.Join(root, ".agents", "skills", "orders-conventions")
	require.NoError(t, os.MkdirAll(skillDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("---\nname: orders-conventions\ndescription: Orders skill\n---\n# Orders\n"), 0o644))

	// 1. Spec with older verified_at than nested git commit -> code-drift (suspect).
	ordersSpec := `---
title: Orders Spec
domain: orders
kind: spec
status: active
anchors:
  - "orders-api/invoice.go#BuildInvoice"
verified_at: 2026-11-20
---

# Orders Spec

Details.
`
	require.NoError(t, os.WriteFile(filepath.Join(root, "kb", "specs", "orders.md"), []byte(ordersSpec), 0o644))

	// 2. Spec with substring-only symbol ("BuildInv" inside BuildInvoiceHelper must NOT match!), missing path, and escaping path.
	brokenSpec := `---
title: Broken Anchors
domain: orders
kind: runbook
status: active
anchors:
  - "orders-api/invoice.go#BuildInv"
  - "orders-api/missing.go"
  - "../../etc/passwd"
---

# Broken
`
	require.NoError(t, os.WriteFile(filepath.Join(root, "kb", "runbooks", "broken.md"), []byte(brokenSpec), 0o644))

	// 3. Superseded without target -> error.
	require.NoError(t, os.WriteFile(filepath.Join(root, "kb", "decisions", "bad-sup.md"), []byte("---\ntitle: Old\ndomain: orders\nkind: decision\nstatus: superseded\n---\n# Old\n"), 0o644))

	// 4. Corrupted frontmatter in one file must NOT crash scan of healthy docs.
	require.NoError(t, os.WriteFile(filepath.Join(root, "kb", "decisions", "corrupt.md"), []byte("---\ntitle: [unclosed\n"), 0o644))

	// 5. Stray dated report in docs/ -> warn, while ignored-2026-10-05.md is skipped by IgnoreGlobs.
	require.NoError(t, os.MkdirAll(filepath.Join(root, "docs"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "docs", "incident-2026-10-05.md"), []byte("# Old Incident\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "docs", "ignored-2026-10-05.md"), []byte("# Ignored\n"), 0o644))

	// 6. Break mirror AGENTS.md -> mirror-drift, overflow inbox -> inbox-overflow, leave INDEX.md stale -> index-stale.
	require.NoError(t, os.Remove(filepath.Join(root, "AGENTS.md")))
	require.NoError(t, os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte("diverged"), 0o644))
	_, err = workspace.AppendNote(root, cfg, "orders", "note 1", fixedNow)
	require.NoError(t, err)
	_, err = workspace.AppendNote(root, cfg, "orders", "note 2", fixedNow)
	require.NoError(t, err)

	rep := workspace.Check(context.Background(), root, cfg)
	codes := make(map[string]enum.Severity)
	for _, f := range rep.Findings {
		codes[f.Code] = f.Severity
	}

	assert.Equal(t, enum.SeveritySuspect, codes["code-drift"])
	assert.Equal(t, enum.SeverityError, codes["anchor-symbol-missing"])
	assert.Equal(t, enum.SeverityError, codes["anchor-missing"])
	assert.Equal(t, enum.SeverityError, codes["anchor-outside-root"])
	assert.Equal(t, enum.SeverityError, codes["verified-at-missing"])
	assert.Equal(t, enum.SeverityError, codes["superseded-target-missing"])
	assert.Equal(t, enum.SeverityError, codes["frontmatter-invalid"])
	assert.Equal(t, enum.SeverityError, codes["mirror-drift"])
	assert.Equal(t, enum.SeverityError, codes["index-stale"])
	assert.Equal(t, enum.SeverityWarn, codes["inbox-overflow"])
	assert.Equal(t, enum.SeverityWarn, codes["dated-report-outside-archive"])

	// Canceled context must report git-check-failed instead of silently hiding drift!
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	repCanceled := workspace.Check(canceledCtx, root, cfg)
	hasGitFail := false
	for _, f := range repCanceled.Findings {
		if f.Code == "git-check-failed" {
			hasGitFail = true
		}
	}
	assert.True(t, hasGitFail, "expected git-check-failed when git command fails under canceled context")
}

func TestChangePathTraversalBlocked(t *testing.T) {
	root := t.TempDir()
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	_, err := workspace.Init(root, workspace.InitOptions{ProjectName: "demo", Now: now})
	require.NoError(t, err)
	cfg, err := config.Load(root)
	require.NoError(t, err)

	_, err = workspace.CreateChange(root, cfg, "../escape", "platform", "Title", now)
	assert.ErrorIs(t, err, kberrors.ErrInvalidArguments)

	_, err = workspace.ArchiveChange(root, cfg, "../escape", now)
	assert.ErrorIs(t, err, kberrors.ErrInvalidArguments)

	_, err = workspace.ArchiveChange(root, cfg, "nonexistent-slug", now)
	assert.ErrorIs(t, err, kberrors.ErrChangeNotFound)
}

func TestSearchRussianStemmingSynonymsAndArchiveIsolation(t *testing.T) {
	root := t.TempDir()
	_, err := workspace.Init(root, workspace.InitOptions{
		ProjectName: "acme-shop",
		SyncMirrors: true,
		Now:         time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC),
	})
	require.NoError(t, err)

	cfg, err := config.Load(root)
	require.NoError(t, err)
	cfg.Synonyms = [][]string{
		{"трекер", "linear"},
		{"пустышка", "empty_cart", "no_items_err"},
	}
	cfg.Domains = append(cfg.Domains, config.DomainConfig{
		ID:       "checkout",
		Title:    "Оформление заказа",
		Triggers: []string{"корзина", "оплата"},
	})
	require.NoError(t, config.Save(root, cfg))

	checkoutSpec := `---
title: Корзина и витрина
domain: checkout
kind: spec
status: active
triggers: [checkout, витрина]
anchors: ["kb.yaml"]
verified_at: 2026-12-03
---

# Оформление заказа

## Отказ при пустом заказе на витрине

При событии no_items_err счётчик фиксирует причину отказа. Задачи заводятся в Linear.
`
	require.NoError(t, os.WriteFile(filepath.Join(root, "kb", "specs", "checkout.md"), []byte(checkoutSpec), 0o644))

	supersededADR := `---
title: Старая схема шифрования
domain: platform
kind: decision
status: superseded
superseded_by: platform
---

# Старое шифрование

Раньше ключи лежали в legacy_gpg_keyring.
`
	require.NoError(t, os.WriteFile(filepath.Join(root, "kb", "decisions", "adr-001-gpg.md"), []byte(supersededADR), 0o644))

	archiveReport := "# Разбор аварии gateway_october_outage\n\nСтарый отчёт.\n"
	require.NoError(t, os.WriteFile(filepath.Join(root, "archive", "reports", "gateway-2026-10-05.md"), []byte(archiveReport), 0o644))

	hits, _ := workspace.Search(root, cfg, workspace.SearchOptions{
		Query: "пустышка на витринах и задача в трекере",
	})
	require.NotEmpty(t, hits)
	assert.Equal(t, "kb/specs/checkout.md", hits[0].RelPath)

	sopsHits, _ := workspace.Search(root, cfg, workspace.SearchOptions{
		Query: "legacy_gpg_keyring",
	})
	assert.Empty(t, sopsHits)

	archHidden, _ := workspace.Search(root, cfg, workspace.SearchOptions{
		Query: "gateway_october_outage",
	})
	assert.Empty(t, archHidden)

	archVisible, archFindings := workspace.Search(root, cfg, workspace.SearchOptions{
		Query:          "gateway_october_outage",
		IncludeArchive: true,
	})
	require.Len(t, archVisible, 1)
	assert.Empty(t, archFindings)
	assert.Equal(t, "archive/reports/gateway-2026-10-05.md", archVisible[0].RelPath)

	// Historical archive file with broken/legacy YAML frontmatter must NOT emit frontmatter-invalid noise
	legacyBrokenArchive := "---\ntitle: [unclosed legacy yaml\n---\n# Legacy Audit nginx_hsts_fix_marker\n"
	require.NoError(t, os.WriteFile(filepath.Join(root, "archive", "reports", "legacy-2026-09-01.md"), []byte(legacyBrokenArchive), 0o644))
	legacyHits, legacyFindings := workspace.Search(root, cfg, workspace.SearchOptions{
		Query:          "nginx_hsts_fix_marker",
		IncludeArchive: true,
	})
	require.Len(t, legacyHits, 1)
	assert.Empty(t, legacyFindings, "lenient archive parser must not emit frontmatter errors on historical files")
}

func TestConcurrentInboxAppendAndMissingTrailingNewline(t *testing.T) {
	root := t.TempDir()
	_, err := workspace.Init(root, workspace.InitOptions{
		ProjectName: "demo",
		Now:         time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC),
	})
	require.NoError(t, err)
	cfg, err := config.Load(root)
	require.NoError(t, err)

	// Simulate manual edit leaving inbox.md without trailing newline
	inboxFile := filepath.Join(root, "kb", "inbox.md")
	require.NoError(t, os.WriteFile(inboxFile, []byte("# Header without newline"), 0o644))

	_, err = workspace.AppendNote(root, cfg, "unknown-domain", "fact", time.Now())
	assert.ErrorIs(t, err, kberrors.ErrDomainNotFound)

	_, err = workspace.AppendNote(root, cfg, "platform", "   ", time.Now())
	assert.ErrorIs(t, err, kberrors.ErrInvalidArguments)

	const workers = 20
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := range workers {
		go func(idx int) {
			defer wg.Done()
			_, aerr := workspace.AppendNote(root, cfg, "platform", fmt.Sprintf("observation number %d", idx), time.Date(2026, 12, 3, 15, 0, 0, 0, time.UTC))
			assert.NoError(t, aerr)
		}(i)
	}
	wg.Wait()

	raw, err := os.ReadFile(inboxFile)
	require.NoError(t, err)
	lines := 0
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.HasPrefix(line, "- [") {
			lines++
		}
	}
	assert.Equal(t, workers, lines)
}

func TestSubprojectsCoverageAndNestedKBGate(t *testing.T) {
	root := t.TempDir()
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	_, err := workspace.Init(root, workspace.InitOptions{ProjectName: "multi", Now: now})
	require.NoError(t, err)

	// Create 3 nested git subprojects: covered, uncovered, and ignored
	for _, sub := range []string{"svc-covered", "svc-uncovered", "svc-ignored"} {
		dir := filepath.Join(root, sub)
		require.NoError(t, os.MkdirAll(dir, 0o755))
		runGit(t, dir, "init", "-b", "main")
		require.NoError(t, os.WriteFile(filepath.Join(dir, "CLAUDE.md"), []byte("# Local doc\n"), 0o644))
	}

	// Running kb init inside a nested subproject must be rejected when root already has kb.yaml
	_, nestedInitErr := workspace.Init(filepath.Join(root, "svc-covered"), workspace.InitOptions{Now: now})
	require.ErrorIs(t, nestedInitErr, kberrors.ErrInvalidConfig)

	// Put an illegal nested kb.yaml inside svc-uncovered manually to verify check catches it
	require.NoError(t, os.WriteFile(filepath.Join(root, "svc-uncovered", "kb.yaml"), []byte("project: nested\n"), 0o644))

	cfg, err := config.Load(root)
	require.NoError(t, err)
	cfg.IgnoreSubprojects = []string{"svc-ignored"}
	require.NoError(t, config.Save(root, cfg))

	// Cover svc-covered in platform.md
	spec := `---
title: Platform
domain: platform
kind: spec
status: active
anchors: ["svc-covered/CLAUDE.md"]
verified_at: 2026-12-03
---

# Platform
`
	require.NoError(t, os.WriteFile(filepath.Join(root, "kb", "specs", "platform.md"), []byte(spec), 0o644))
	docs, _ := workspace.ScanCanon(root, cfg)
	_, err = workspace.WriteIndex(root, cfg, docs)
	require.NoError(t, err)

	subs, findings := workspace.DiscoverSubprojects(context.Background(), root, cfg, docs)
	require.Len(t, subs, 3)

	byPath := make(map[string]workspace.SubprojectStatus)
	for _, s := range subs {
		byPath[s.RelPath] = s
	}
	assert.True(t, byPath["svc-covered"].Covered)
	assert.False(t, byPath["svc-uncovered"].Covered)
	assert.True(t, byPath["svc-ignored"].Ignored)

	codes := make(map[string]enum.Severity)
	for _, f := range findings {
		codes[f.Code] = f.Severity
	}
	assert.Equal(t, enum.SeverityError, codes["nested-kb-forbidden"])
	assert.Equal(t, enum.SeverityWarn, codes["subproject-uncovered"])
}

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	require.NoErrorf(t, err, "git %v failed: %s", args, string(out))
}

func runGitEnv(t *testing.T, dir string, extraEnv []string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), extraEnv...)
	out, err := cmd.CombinedOutput()
	require.NoErrorf(t, err, "git %v failed: %s", args, string(out))
}
