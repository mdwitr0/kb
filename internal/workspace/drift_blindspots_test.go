package workspace_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mdwitr0/kb/internal/config"
	"github.com/mdwitr0/kb/internal/enum"
	"github.com/mdwitr0/kb/internal/workspace"
)

func TestDriftBlindSpot1_FeatureBranchMergeWithOlderCommitDate(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()

	runGit(t, root, "init", "-b", "main")
	runGit(t, root, "config", "user.name", "Test")
	runGit(t, root, "config", "user.email", "test@example.com")

	_, err := workspace.Init(root, workspace.InitOptions{
		ProjectName: "merge-repro",
		Language:    enum.LangEN,
		Now:         time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC),
	})
	require.NoError(t, err)

	cfg, err := config.Load(root)
	require.NoError(t, err)
	cfg.Domains = append(cfg.Domains, config.DomainConfig{ID: "billing", Title: "Billing"})
	require.NoError(t, config.Save(root, cfg))

	svcDir := filepath.Join(root, "services", "billing")
	require.NoError(t, os.MkdirAll(svcDir, 0o755))
	payFile := filepath.Join(svcDir, "pay.go")
	require.NoError(t, os.WriteFile(payFile, []byte("package billing\n\nfunc Pay() int { return 1 }\n"), 0o644))

	// Dec 1: initial commit on main
	commitAt(t, root, "2026-12-01T10:00:00Z", "feat: initial billing")

	// Dec 2: feature branch modifies pay.go
	runGit(t, root, "checkout", "-b", "feat/fee")
	require.NoError(t, os.WriteFile(payFile, []byte("package billing\n\nfunc Pay() int { return 2 }\n"), 0o644))
	commitAt(t, root, "2026-12-02T12:00:00Z", "feat(billing): bump fee to 2 on branch")

	// Dec 3: back on main, billing spec is verified & committed
	runGit(t, root, "checkout", "main")
	specPath := filepath.Join(root, "kb", "specs", "billing.md")
	specBody := `---
title: "Billing"
domain: "billing"
kind: spec
status: active
anchors:
  - "services/billing/pay.go#Pay"
verified_at: 2026-12-03
---

# Billing

Fee is 1.
`
	require.NoError(t, os.WriteFile(specPath, []byte(specBody), 0o644))
	docs, _ := workspace.ScanCanon(root, cfg)
	_, err = workspace.WriteIndex(root, cfg, docs)
	require.NoError(t, err)
	commitAt(t, root, "2026-12-03T12:00:00Z", "docs(kb): verify billing spec on Dec 3")

	// Dec 5: merge feat/fee into main (--no-ff, just like a GitHub PR merge)
	runGitEnv(t, root, []string{
		"GIT_AUTHOR_DATE=2026-12-05T14:00:00Z",
		"GIT_COMMITTER_DATE=2026-12-05T14:00:00Z",
	}, "merge", "--no-ff", "feat/fee", "-m", "Merge pull request #12 from feat/fee")

	// BOTH kb check AND kb context MUST detect code-drift!
	rep := workspace.Check(ctx, root, cfg)
	assert.Greater(t, rep.CountBySeverity(enum.SeveritySuspect), 0, "merge of older feature-branch commit must trigger code-drift in kb check")

	pctx, err := workspace.InspectPathContext(ctx, root, cfg, workspace.ContextOptions{
		StartDir: root,
		Paths:    []string{"services/billing"},
	})
	require.NoError(t, err)
	assert.NotEmpty(t, pctx.DriftFindings, "merge of older feature-branch commit must trigger code-drift in kb context")
	require.NotEmpty(t, pctx.DriftLogs, "kb context must list the merged commit")
}

func TestDriftBlindSpot2_DeletedSymbolLeftInCommentAndCyrillicBoundary(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()

	_, err := workspace.Init(root, workspace.InitOptions{
		ProjectName: "sym-repro",
		Language:    enum.LangEN,
		Now:         time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC),
	})
	require.NoError(t, err)

	cfg, err := config.Load(root)
	require.NoError(t, err)
	cfg.Domains = append(cfg.Domains, config.DomainConfig{ID: "billing", Title: "Billing"})
	require.NoError(t, config.Save(root, cfg))

	svcDir := filepath.Join(root, "services", "billing")
	require.NoError(t, os.MkdirAll(svcDir, 0o755))

	// func Pay was removed; name remains only in a comment and string literal, plus a test file!
	payCode := `package billing

// Pay was removed during refactor; use Charge instead.
/* Pay legacy block comment */
const legacyNote = "Pay is deprecated"

func Charge() {}
func Предоплата() {}
`
	require.NoError(t, os.WriteFile(filepath.Join(svcDir, "pay.go"), []byte(payCode), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(svcDir, "pay_test.go"), []byte("package billing\n\nfunc Pay() {}\n"), 0o644))

	specBody := `---
title: "Billing"
domain: "billing"
kind: spec
status: active
anchors:
  - "services/billing/pay.go#Pay"
  - "services/billing#Pay"
  - "services/billing/pay.go#Оплата"
verified_at: 2026-12-04
---

# Billing
`
	require.NoError(t, os.WriteFile(filepath.Join(root, "kb", "specs", "billing.md"), []byte(specBody), 0o644))
	docs, _ := workspace.ScanCanon(root, cfg)
	_, err = workspace.WriteIndex(root, cfg, docs)
	require.NoError(t, err)

	rep := workspace.Check(ctx, root, cfg)
	missingCount := 0
	for _, f := range rep.Findings {
		if f.Code == "anchor-symbol-missing" {
			missingCount++
		}
	}
	assert.Equal(t, 3, missingCount, "comment/string mention, _test.go mock on dir anchor, and Cyrillic substring Предоплата must all fail anchor-symbol-missing")

	// Also verify leftover call site inside another function does NOT count as a declaration,
	// whereas real Cyrillic declaration, grouped const, interface method, Python def, and TS export function DO match!
	richGo := `package billing

const (
	ErrInsufficientFunds = "insufficient_funds"
)

type Gateway interface {
	Refund(id string) error
}

func OtherCaller() {
	DeletedFunc()
}

func Оплата() {}
`
	require.NoError(t, os.WriteFile(filepath.Join(svcDir, "pay.go"), []byte(richGo), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(svcDir, "worker.py"), []byte("# old_job removed\ndef run_settlement(batch_id):\n    return True\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(svcDir, "ui.ts"), []byte("// formatPrice removed\nfunction caller() {\n  DeletedTSCall()\n}\nexport async function renderInvoice(id: string) {}\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(svcDir, "lib.rs"), []byte("pub struct Token<'a>(&'a str);\npub fn verify_sig<'a>(msg: &'a [u8]) -> bool { true }\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(svcDir, "schema.sql"), []byte("CREATE TABLE IF NOT EXISTS ledger_entries (id bigint);\n"), 0o644))

	specBody2 := `---
title: "Billing"
domain: "billing"
kind: spec
status: active
anchors:
  - "services/billing/pay.go#ErrInsufficientFunds"
  - "services/billing/pay.go#Refund"
  - "services/billing/pay.go#Оплата"
  - "services/billing/pay.go#DeletedFunc"
  - "services/billing/worker.py#run_settlement"
  - "services/billing/worker.py#old_job"
  - "services/billing/ui.ts#renderInvoice"
  - "services/billing/ui.ts#formatPrice"
  - "services/billing/ui.ts#DeletedTSCall"
  - "services/billing/lib.rs#verify_sig"
  - "services/billing/schema.sql#ledger_entries"
verified_at: 2026-12-04
---

# Billing
`
	require.NoError(t, os.WriteFile(filepath.Join(root, "kb", "specs", "billing.md"), []byte(specBody2), 0o644))
	docs, _ = workspace.ScanCanon(root, cfg)
	_, err = workspace.WriteIndex(root, cfg, docs)
	require.NoError(t, err)

	rep2 := workspace.Check(ctx, root, cfg)
	var missingMsgs []string
	for _, f := range rep2.Findings {
		if f.Code == "anchor-symbol-missing" {
			missingMsgs = append(missingMsgs, f.Message)
		}
	}
	require.Len(t, missingMsgs, 4, "DeletedFunc, old_job, formatPrice, and DeletedTSCall should be missing: %v", missingMsgs)
}

func TestDriftBlindSpot3_VerifiedMorningEditedEveningSameDay(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()

	runGit(t, root, "init", "-b", "main")
	runGit(t, root, "config", "user.name", "Test")
	runGit(t, root, "config", "user.email", "test@example.com")

	_, err := workspace.Init(root, workspace.InitOptions{
		ProjectName: "sameday-repro",
		Language:    enum.LangEN,
		Now:         time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC),
	})
	require.NoError(t, err)

	cfg, err := config.Load(root)
	require.NoError(t, err)
	cfg.Domains = append(cfg.Domains, config.DomainConfig{ID: "billing", Title: "Billing"})
	require.NoError(t, config.Save(root, cfg))

	svcDir := filepath.Join(root, "services", "billing")
	require.NoError(t, os.MkdirAll(svcDir, 0o755))
	payFile := filepath.Join(svcDir, "pay.go")
	require.NoError(t, os.WriteFile(payFile, []byte("package billing\n\nfunc Pay() int { return 1 }\n"), 0o644))

	specPath := filepath.Join(root, "kb", "specs", "billing.md")
	specBody := `---
title: "Billing"
domain: "billing"
kind: spec
status: active
anchors:
  - "services/billing/pay.go#Pay"
verified_at: 2026-12-04
---

# Billing
`
	require.NoError(t, os.WriteFile(specPath, []byte(specBody), 0o644))
	docs, _ := workspace.ScanCanon(root, cfg)
	_, err = workspace.WriteIndex(root, cfg, docs)
	require.NoError(t, err)

	// 09:00 AM on Dec 4: spec verified & committed
	commitAt(t, root, "2026-12-04T09:00:00Z", "docs(kb): verify billing in the morning")

	// 21:00 PM on Dec 4 (same day!): code edited without touching spec
	require.NoError(t, os.WriteFile(payFile, []byte("package billing\n\nfunc Pay() int { return 99 }\n"), 0o644))
	commitAt(t, root, "2026-12-04T21:00:00Z", "feat(billing): change payout amount in the evening")

	rep := workspace.Check(ctx, root, cfg)
	assert.Greater(t, rep.CountBySeverity(enum.SeveritySuspect), 0, "evening commit after morning spec verification on same day must trigger code-drift")

	pctx, err := workspace.InspectPathContext(ctx, root, cfg, workspace.ContextOptions{
		StartDir: root,
		Paths:    []string{"services/billing"},
	})
	require.NoError(t, err)
	assert.NotEmpty(t, pctx.DriftFindings, "kb context must agree with kb check on same-day drift")
	require.NotEmpty(t, pctx.DriftLogs)

	// Stamp verified_commit via StampSpecs -> check becomes clean, atomic code+spec commit stays clean, next code-only commit triggers drift!
	stamped, err := workspace.StampSpecs(ctx, root, cfg, []string{"billing"}, false, time.Date(2026, 12, 4, 22, 0, 0, 0, time.UTC))
	require.NoError(t, err)
	assert.Equal(t, []string{"kb/specs/billing.md"}, stamped)

	rawStamped, err := os.ReadFile(specPath)
	require.NoError(t, err)
	assert.Contains(t, string(rawStamped), "verified_commit:")

	docs, _ = workspace.ScanCanon(root, cfg)
	_, err = workspace.WriteIndex(root, cfg, docs)
	require.NoError(t, err)
	commitAt(t, root, "2026-12-04T22:05:00Z", "docs(kb): stamp billing spec")

	repClean := workspace.Check(ctx, root, cfg)
	assert.Equal(t, 0, repClean.CountBySeverity(enum.SeveritySuspect), "stamped spec must have 0 suspect drift")

	// Atomic PR commit updating BOTH pay.go and billing.md together
	require.NoError(t, os.WriteFile(payFile, []byte("package billing\n\nfunc Pay() int { return 150 }\n"), 0o644))
	_, err = workspace.StampSpecs(ctx, root, cfg, []string{"billing"}, false, time.Date(2026, 12, 4, 23, 0, 0, 0, time.UTC))
	require.NoError(t, err)
	docs, _ = workspace.ScanCanon(root, cfg)
	_, err = workspace.WriteIndex(root, cfg, docs)
	require.NoError(t, err)
	commitAt(t, root, "2026-12-04T23:00:00Z", "feat(billing): update Pay and spec atomically")

	repAtomic := workspace.Check(ctx, root, cfg)
	assert.Equal(t, 0, repAtomic.CountBySeverity(enum.SeveritySuspect), "atomic commit updating code + spec together must not trigger false drift")

	// Subsequent code-only commit on same day MUST trigger drift immediately
	require.NoError(t, os.WriteFile(payFile, []byte("package billing\n\nfunc Pay() int { return 200 }\n"), 0o644))
	commitAt(t, root, "2026-12-04T23:30:00Z", "fix(billing): silent hotfix without spec update")

	repAfter := workspace.Check(ctx, root, cfg)
	assert.Greater(t, repAfter.CountBySeverity(enum.SeveritySuspect), 0, "code commit after atomic spec commit must trigger drift")
}

func TestDriftReverseMergeMultiRepoStampAndMissingCommit(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()

	runGit(t, root, "init", "-b", "main")
	runGit(t, root, "config", "user.name", "Test")
	runGit(t, root, "config", "user.email", "test@example.com")

	_, err := workspace.Init(root, workspace.InitOptions{
		ProjectName: "multi-repro",
		Language:    enum.LangEN,
		Now:         time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC),
	})
	require.NoError(t, err)

	cfg, err := config.Load(root)
	require.NoError(t, err)
	cfg.Domains = append(cfg.Domains, config.DomainConfig{ID: "billing", Title: "Billing"})
	require.NoError(t, config.Save(root, cfg))

	// Create root service + nested subrepository with its own .git
	rootSvc := filepath.Join(root, "pkg", "core")
	require.NoError(t, os.MkdirAll(rootSvc, 0o755))
	coreFile := filepath.Join(rootSvc, "core.go")
	require.NoError(t, os.WriteFile(coreFile, []byte("package core\n\nfunc Init() {}\n"), 0o644))

	subRepo := filepath.Join(root, "services", "pay")
	require.NoError(t, os.MkdirAll(subRepo, 0o755))
	runGit(t, subRepo, "init", "-b", "main")
	runGit(t, subRepo, "config", "user.name", "Test")
	runGit(t, subRepo, "config", "user.email", "test@example.com")
	subPay := filepath.Join(subRepo, "pay.go")
	require.NoError(t, os.WriteFile(subPay, []byte("package pay\n\nfunc Charge() {}\n"), 0o644))
	commitAt(t, subRepo, "2026-12-01T10:00:00Z", "init subrepo")

	specPath := filepath.Join(root, "kb", "specs", "billing.md")
	specBody := `---
title: "Billing"
domain: "billing"
kind: spec
status: active
anchors:
  - "pkg/core/core.go#Init"
  - "services/pay/pay.go#Charge"
verified_at: 2026-12-01
---

# Billing
`
	require.NoError(t, os.WriteFile(specPath, []byte(specBody), 0o644))
	docs, _ := workspace.ScanCanon(root, cfg)
	_, err = workspace.WriteIndex(root, cfg, docs)
	require.NoError(t, err)
	commitAt(t, root, "2026-12-01T10:05:00Z", "init root")

	// Branch feat off root BEFORE main updates core.go + stamps multi-repo spec
	runGit(t, root, "checkout", "-b", "feat/unrelated")
	require.NoError(t, os.WriteFile(filepath.Join(root, "README.md"), []byte("# Unrelated\n"), 0o644))
	commitAt(t, root, "2026-12-02T10:00:00Z", "docs: readme on branch")

	// On main: update core.go AND stamp multi-repo spec (records map {"." : sha, "services/pay": sha})
	runGit(t, root, "checkout", "main")
	require.NoError(t, os.WriteFile(coreFile, []byte("package core\n\nfunc Init() { _ = 1 }\n"), 0o644))
	commitAt(t, root, "2026-12-03T10:00:00Z", "feat: update core before stamp")
	_, err = workspace.StampSpecs(ctx, root, cfg, nil, true, time.Date(2026, 12, 3, 10, 5, 0, 0, time.UTC))
	require.NoError(t, err)
	rawSpec, err := os.ReadFile(specPath)
	require.NoError(t, err)
	assert.Contains(t, string(rawSpec), `"services/pay":`)
	docs, _ = workspace.ScanCanon(root, cfg)
	_, err = workspace.WriteIndex(root, cfg, docs)
	require.NoError(t, err)
	commitAt(t, root, "2026-12-03T10:06:00Z", "docs(kb): stamp all")

	// Reverse merge: feat/unrelated merges main -> core.go must NOT produce false-positive drift!
	runGit(t, root, "checkout", "feat/unrelated")
	runGitEnv(t, root, []string{
		"GIT_AUTHOR_DATE=2026-12-04T10:00:00Z",
		"GIT_COMMITTER_DATE=2026-12-04T10:00:00Z",
	}, "merge", "--no-ff", "main", "-m", "Merge main into feat/unrelated")

	repReverse := workspace.Check(ctx, root, cfg)
	assert.Equal(t, 0, repReverse.CountBySeverity(enum.SeveritySuspect), "merging main into feature branch must not trigger false drift on untouched anchors")

	// Subrepo commit after stamped SHA -> MUST trigger code-drift!
	require.NoError(t, os.WriteFile(subPay, []byte("package pay\n\nfunc Charge() { _ = 2 }\n"), 0o644))
	commitAt(t, subRepo, "2026-12-01T05:00:00Z", "backdated commit in subrepo after stamp")
	repSubDrift := workspace.Check(ctx, root, cfg)
	assert.Greater(t, repSubDrift.CountBySeverity(enum.SeveritySuspect), 0, "new commit in subrepo (even with backdated date) must trigger code-drift against verified_commit")

	// Missing/gc'd verified_commit SHA -> MUST trigger suspect code-drift asking to re-verify
	badSHA := strings.Replace(string(rawSpec), "services/pay:", "services/pay: deadbeefdeadbeef\n  unused:", 1)
	_ = badSHA
	require.NoError(t, os.WriteFile(specPath, []byte(`---
title: "Billing"
domain: "billing"
kind: spec
status: active
anchors:
  - "pkg/core/core.go#Init"
verified_at: 2026-12-03
verified_commit: "deadbeefdeadbeefdeadbeefdeadbeefdeadbeef"
---

# Billing
`), 0o644))
	repMissingSHA := workspace.Check(ctx, root, cfg)
	assert.Greater(t, repMissingSHA.CountBySeverity(enum.SeveritySuspect), 0, "missing verified_commit SHA must emit suspect code-drift")

	// Repeated kb change sync refreshes verified_commit to new HEAD + non-ASCII path in git is tracked without quotePath issues
	cyrDir := filepath.Join(root, "services", "оплата")
	require.NoError(t, os.MkdirAll(cyrDir, 0o755))
	cyrFile := filepath.Join(cyrDir, "тариф.go")
	require.NoError(t, os.WriteFile(cyrFile, []byte("package pay\n\nfunc Тариф() int { return 1 }\n"), 0o644))
	commitAt(t, root, "2026-12-04T12:00:00Z", "feat: add cyrillic path")

	deltaPath, err := workspace.CreateChange(root, cfg, "refresh-sha", "billing", "Refresh SHA", time.Date(2026, 12, 4, 12, 5, 0, 0, time.UTC))
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(deltaPath, []byte("---\nslug: \"refresh-sha\"\ndomain: \"billing\"\ntarget_spec: \"kb/specs/billing.md\"\ncreated_at: 2026-12-04\n---\n\n# Refresh\n\n## MODIFIED\n\n- Updated tariff.\n"), 0o644))
	require.NoError(t, os.WriteFile(specPath, []byte("---\ntitle: \"Billing\"\ndomain: \"billing\"\nkind: spec\nstatus: active\nanchors:\n  - \"services/оплата/тариф.go#Тариф\"\nverified_at: 2026-12-04\nverified_commit: \"deadbeefdead\"\n---\n\n# Billing\n"), 0o644))

	_, err = workspace.ArchiveChange(root, cfg, "refresh-sha", time.Date(2026, 12, 4, 12, 10, 0, 0, time.UTC))
	require.NoError(t, err)
	syncedSpec, err := os.ReadFile(specPath)
	require.NoError(t, err)
	assert.NotContains(t, string(syncedSpec), "deadbeefdead", "ArchiveChange must overwrite stale verified_commit with current HEAD")
	commitAt(t, root, "2026-12-04T12:11:00Z", "docs(kb): archive refresh-sha")

	require.NoError(t, os.WriteFile(cyrFile, []byte("package pay\n\nfunc Тариф() int { return 2 }\n"), 0o644))
	commitAt(t, root, "2026-12-04T12:20:00Z", "feat: update cyrillic file")
	repCyr := workspace.Check(ctx, root, cfg)
	assert.Greater(t, repCyr.CountBySeverity(enum.SeveritySuspect), 0, "drift on non-ASCII file path must be detected")

	// Shallow CI clone (--depth=1) where older verified_commit is pruned must NOT emit false missing-SHA drift
	_, err = workspace.StampSpecs(ctx, root, cfg, []string{"billing"}, false, time.Date(2026, 12, 4, 13, 0, 0, 0, time.UTC))
	require.NoError(t, err)
	docs, _ = workspace.ScanCanon(root, cfg)
	_, err = workspace.WriteIndex(root, cfg, docs)
	require.NoError(t, err)
	commitAt(t, root, "2026-12-04T13:01:00Z", "docs(kb): stamp billing before shallow clone")

	shallowDir := filepath.Join(t.TempDir(), "shallow")
	runGit(t, root, "clone", "--depth=1", "file://"+root, shallowDir)
	shallowCfg, err := config.Load(shallowDir)
	require.NoError(t, err)
	repShallow := workspace.Check(ctx, shallowDir, shallowCfg)
	assert.Equal(t, 0, repShallow.CountBySeverity(enum.SeveritySuspect), "shallow --depth=1 CI clone must not fail on pruned parent verified_commit: %+v", repShallow.Findings)
}

func commitAt(t *testing.T, dir string, iso string, msg string) {
	t.Helper()
	runGitEnv(t, dir, []string{
		"GIT_AUTHOR_DATE=" + iso,
		"GIT_COMMITTER_DATE=" + iso,
	}, "add", "-A")
	runGitEnv(t, dir, []string{
		"GIT_AUTHOR_DATE=" + iso,
		"GIT_COMMITTER_DATE=" + iso,
	}, "commit", "-m", msg)
}
