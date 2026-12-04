package workspace

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/mdwitr0/kb/internal/config"
	"github.com/mdwitr0/kb/internal/domain"
	"github.com/mdwitr0/kb/internal/enum"
)

var datedReportRe = regexp.MustCompile(`(?:^|[-_.])20\d{2}[-.]\d{2}(?:[-.]\d{2})?(?:[-_.]|\.md$)`)

type CheckReport struct {
	DocsCount   int
	Subprojects []SubprojectStatus
	Findings    []domain.Finding
}

func (r CheckReport) HasErrors(strict bool) bool {
	for _, f := range r.Findings {
		if f.Severity == enum.SeverityError {
			return true
		}
		if strict && (f.Severity == enum.SeveritySuspect || f.Severity == enum.SeverityWarn) {
			return true
		}
	}
	return false
}

func (r CheckReport) CountBySeverity(sev enum.Severity) int {
	n := 0
	for _, f := range r.Findings {
		if f.Severity == sev {
			n++
		}
	}
	return n
}

func Check(ctx context.Context, rootDir string, cfg config.Config) CheckReport {
	docs, findings := ScanCanon(rootDir, cfg)
	findings = append(findings, checkRootInstruction(rootDir, cfg)...)
	findings = append(findings, checkInbox(rootDir, cfg)...)
	findings = append(findings, checkDocsMetadataAndAnchors(ctx, rootDir, cfg, docs)...)
	subs, subFindings := DiscoverSubprojects(ctx, rootDir, cfg, docs)
	findings = append(findings, subFindings...)
	findings = append(findings, checkStrayDatedReports(rootDir, cfg)...)
	findings = append(findings, checkIndexFreshness(rootDir, cfg, docs)...)

	return CheckReport{
		DocsCount:   len(docs),
		Subprojects: subs,
		Findings:    findings,
	}
}

func checkRootInstruction(rootDir string, cfg config.Config) []domain.Finding {
	var out []domain.Finding
	master := strings.TrimSpace(cfg.RootInstruction.Master)
	if master == "" {
		return nil
	}
	masterAbs := filepath.Join(rootDir, filepath.FromSlash(master))
	masterBytes, err := os.ReadFile(masterAbs)
	if err != nil {
		out = append(out, domain.Finding{
			Severity: enum.SeverityError,
			Code:     "root-missing",
			RelPath:  master,
			Message:  "master root instruction file not found",
		})
		return out
	}
	if int64(len(masterBytes)) > cfg.RootInstruction.MaxBytes {
		out = append(out, domain.Finding{
			Severity: enum.SeverityError,
			Code:     "budget-exceeded",
			RelPath:  master,
			Message:  fmt.Sprintf("size %d bytes exceeds root max_bytes %d", len(masterBytes), cfg.RootInstruction.MaxBytes),
		})
	}

	for _, mirror := range cfg.RootInstruction.Mirrors {
		mirror = strings.TrimSpace(mirror)
		if mirror == "" || mirror == master {
			continue
		}
		mirrorAbs := filepath.Join(rootDir, filepath.FromSlash(mirror))
		lstat, lerr := os.Lstat(mirrorAbs)
		if lerr != nil {
			out = append(out, domain.Finding{
				Severity: enum.SeverityError,
				Code:     "mirror-missing",
				RelPath:  mirror,
				Message:  fmt.Sprintf("mirror of %s does not exist", master),
			})
			continue
		}
		if lstat.Mode()&os.ModeSymlink != 0 {
			resolved, rerr := filepath.EvalSymlinks(mirrorAbs)
			masterResolved, merr := filepath.EvalSymlinks(masterAbs)
			if rerr != nil || merr != nil || resolved != masterResolved {
				out = append(out, domain.Finding{
					Severity: enum.SeverityError,
					Code:     "mirror-broken",
					RelPath:  mirror,
					Message:  fmt.Sprintf("symlink does not resolve to %s", master),
				})
			}
			continue
		}
		mirrorBytes, rerr := os.ReadFile(mirrorAbs)
		if rerr != nil || !bytes.Equal(mirrorBytes, masterBytes) {
			out = append(out, domain.Finding{
				Severity: enum.SeverityError,
				Code:     "mirror-drift",
				RelPath:  mirror,
				Message:  fmt.Sprintf("diverges from %s (make it a symlink to %s)", master, master),
			})
		}
	}
	return out
}

func checkInbox(rootDir string, cfg config.Config) []domain.Finding {
	inboxRel := filepath.ToSlash(filepath.Join(cfg.KBDir, InboxFileName))
	inboxAbs := filepath.Join(rootDir, filepath.FromSlash(inboxRel))
	raw, err := os.ReadFile(inboxAbs)
	if err != nil {
		return nil
	}
	entries := 0
	for _, line := range strings.Split(string(raw), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "- ") || strings.HasPrefix(trimmed, "* ") {
			entries++
		}
	}
	if entries > cfg.Budgets.InboxMaxLines {
		return []domain.Finding{{
			Severity: enum.SeverityWarn,
			Code:     "inbox-overflow",
			RelPath:  inboxRel,
			Message:  fmt.Sprintf("inbox has %d entries (max %d); consolidate into specs/decisions", entries, cfg.Budgets.InboxMaxLines),
		}}
	}
	return nil
}

func checkStrayDatedReports(rootDir string, cfg config.Config) []domain.Finding {
	var out []domain.Finding
	archPrefix := filepath.ToSlash(cfg.ArchiveDir) + "/"
	changesPrefix := filepath.ToSlash(cfg.ChangesDir) + "/"
	kbDecisionsPrefix := filepath.ToSlash(filepath.Join(cfg.KBDir, "decisions")) + "/"

	for _, dirRel := range cfg.ReportScanDirs {
		dirAbs := filepath.Join(rootDir, filepath.FromSlash(dirRel))
		if !isWithinRoot(rootDir, dirAbs) {
			continue
		}
		entries, err := os.ReadDir(dirAbs)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			name := entry.Name()
			if !strings.HasSuffix(strings.ToLower(name), ".md") {
				continue
			}
			rel, relErr := filepath.Rel(rootDir, filepath.Join(dirAbs, name))
			if relErr != nil {
				continue
			}
			relSlash := filepath.ToSlash(rel)
			if strings.HasPrefix(relSlash, archPrefix) ||
				strings.HasPrefix(relSlash, changesPrefix) ||
				strings.HasPrefix(relSlash, kbDecisionsPrefix) ||
				MatchesAnyGlob(relSlash, cfg.IgnoreGlobs) {
				continue
			}
			if datedReportRe.MatchString(strings.ToLower(name)) {
				out = append(out, domain.Finding{
					Severity: enum.SeverityWarn,
					Code:     "dated-report-outside-archive",
					RelPath:  relSlash,
					Message:  fmt.Sprintf("dated report/plan found outside %s/; move historical snapshots to %s/reports/", cfg.ArchiveDir, cfg.ArchiveDir),
				})
			}
		}
	}
	return out
}

func checkIndexFreshness(rootDir string, cfg config.Config, docs []domain.Document) []domain.Finding {
	indexRel := filepath.ToSlash(filepath.Join(cfg.KBDir, IndexFileName))
	indexAbs := filepath.Join(rootDir, filepath.FromSlash(indexRel))
	expected := RenderIndex(cfg, docs)
	actualBytes, err := os.ReadFile(indexAbs)
	if err != nil {
		return []domain.Finding{{
			Severity: enum.SeverityError,
			Code:     "index-missing",
			RelPath:  indexRel,
			Message:  "kb index file is missing; run `kb index`",
		}}
	}
	if int64(len(actualBytes)) > cfg.Budgets.IndexMaxBytes {
		return []domain.Finding{{
			Severity: enum.SeverityError,
			Code:     "budget-exceeded",
			RelPath:  indexRel,
			Message:  fmt.Sprintf("index size %d bytes exceeds index_max_bytes %d", len(actualBytes), cfg.Budgets.IndexMaxBytes),
		}}
	}
	if string(actualBytes) != expected {
		return []domain.Finding{{
			Severity: enum.SeverityError,
			Code:     "index-stale",
			RelPath:  indexRel,
			Message:  "index is out of sync with documents; run `kb index`",
		}}
	}
	return nil
}
