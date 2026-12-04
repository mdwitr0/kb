package workspace

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/mdwitr0/kb/internal/config"
	"github.com/mdwitr0/kb/internal/domain"
	"github.com/mdwitr0/kb/internal/enum"
)

const maxDriftCommitList = 5

type driftEngine struct {
	rootAbs      string
	repos        map[string]*repoGitState
	commitExists map[string]bool
	rangeCache   map[string][]gitCommitTouch
	fileTipCache map[string]gitCommitTouch
}

func newDriftEngine(rootAbs string) *driftEngine {
	return &driftEngine{
		rootAbs:      rootAbs,
		repos:        make(map[string]*repoGitState),
		commitExists: make(map[string]bool),
		rangeCache:   make(map[string][]gitCommitTouch),
		fileTipCache: make(map[string]gitCommitTouch),
	}
}

func checkDocsMetadataAndAnchors(ctx context.Context, rootDir string, cfg config.Config, docs []domain.Document) []domain.Finding {
	rootAbs, err := filepath.Abs(rootDir)
	if err != nil {
		rootAbs = rootDir
	}
	eng := newDriftEngine(rootAbs)

	var out []domain.Finding
	docPaths := make(map[string]struct{}, len(docs))
	docBaseIDs := make(map[string]struct{}, len(docs))
	for _, d := range docs {
		docPaths[d.RelPath] = struct{}{}
		base := strings.TrimSuffix(filepath.Base(d.RelPath), filepath.Ext(d.RelPath))
		docBaseIDs[base] = struct{}{}
	}

	for _, doc := range docs {
		if !doc.External && doc.SizeBytes > cfg.Budgets.DocMaxBytes {
			out = append(out, domain.Finding{
				Severity: enum.SeverityError,
				Code:     "budget-exceeded",
				RelPath:  doc.RelPath,
				Message:  fmt.Sprintf("size %d bytes exceeds doc_max_bytes %d; split by subtopic", doc.SizeBytes, cfg.Budgets.DocMaxBytes),
			})
		}
		if doc.Domain == "" || !cfg.HasDomain(doc.Domain) {
			out = append(out, domain.Finding{
				Severity: enum.SeverityError,
				Code:     "domain-unknown",
				RelPath:  doc.RelPath,
				Message:  fmt.Sprintf("domain %q is not declared in kb.yaml", doc.Domain),
			})
		}
		if doc.Status == enum.StatusSuperseded {
			if doc.SupersededBy == "" {
				out = append(out, domain.Finding{
					Severity: enum.SeverityError,
					Code:     "superseded-target-missing",
					RelPath:  doc.RelPath,
					Message:  "status is superseded, but superseded_by is empty",
				})
			} else if _, okPath := docPaths[doc.SupersededBy]; !okPath {
				if _, okID := docBaseIDs[doc.SupersededBy]; !okID {
					out = append(out, domain.Finding{
						Severity: enum.SeverityError,
						Code:     "superseded-target-unknown",
						RelPath:  doc.RelPath,
						Message:  fmt.Sprintf("superseded_by target %q not found in kb", doc.SupersededBy),
					})
				}
			}
			continue
		}
		if doc.Status == enum.StatusDraft {
			continue
		}

		if !doc.External && (doc.Kind == enum.KindSpec || doc.Kind == enum.KindRunbook) && doc.VerifiedAt == "" {
			out = append(out, domain.Finding{
				Severity: enum.SeverityError,
				Code:     "verified-at-missing",
				RelPath:  doc.RelPath,
				Message:  "active spec/runbook inside kb/ must have verified_at: YYYY-MM-DD",
			})
		}

		for _, anchor := range doc.Anchors {
			targetPath, symbol := splitAnchor(anchor)
			if targetPath == "" {
				continue
			}
			normAnchorPath := normalizeAnchorRel(targetPath)
			targetAbs := filepath.Join(rootAbs, filepath.FromSlash(normAnchorPath))
			if !isWithinRoot(rootAbs, targetAbs) {
				out = append(out, domain.Finding{
					Severity: enum.SeverityError,
					Code:     "anchor-outside-root",
					RelPath:  doc.RelPath,
					Anchor:   normAnchorPath,
					Message:  fmt.Sprintf("anchor path %q escapes project root", targetPath),
				})
				continue
			}
			info, statErr := os.Stat(targetAbs)
			if statErr != nil {
				out = append(out, domain.Finding{
					Severity: enum.SeverityError,
					Code:     "anchor-missing",
					RelPath:  doc.RelPath,
					Anchor:   normAnchorPath,
					Message:  fmt.Sprintf("anchor path %q does not exist", targetPath),
				})
				continue
			}
			if symbol != "" {
				found, limitHit := checkAnchorSymbol(ctx, targetAbs, info.IsDir(), symbol)
				if ctx.Err() != nil {
					out = append(out, domain.Finding{
						Severity: enum.SeverityError,
						Code:     "git-check-failed",
						RelPath:  doc.RelPath,
						Anchor:   normAnchorPath,
						Message:  fmt.Sprintf("symbol check interrupted for %q: %v", targetPath, ctx.Err()),
					})
					continue
				}
				if limitHit {
					out = append(out, domain.Finding{
						Severity: enum.SeverityWarn,
						Code:     "anchor-scan-limit",
						RelPath:  doc.RelPath,
						Anchor:   normAnchorPath,
						Message:  fmt.Sprintf("directory %q exceeds %d source files while searching #%s; anchor a narrower package or file", targetPath, maxSymbolScanFiles, symbol),
					})
					continue
				}
				if !found {
					out = append(out, domain.Finding{
						Severity: enum.SeverityError,
						Code:     "anchor-symbol-missing",
						RelPath:  doc.RelPath,
						Anchor:   normAnchorPath,
						Message:  fmt.Sprintf("symbol declaration %q not found in %q", symbol, targetPath),
					})
					continue
				}
			}

			if doc.VerifiedAt != "" || len(doc.VerifiedCommit) > 0 {
				if f := eng.inspectAnchorDrift(ctx, doc, normAnchorPath, targetAbs, info.IsDir()); f != nil {
					out = append(out, *f)
				}
			}
		}
	}
	return out
}

func (e *driftEngine) inspectAnchorDrift(ctx context.Context, doc domain.Document, normAnchor string, targetAbs string, isDir bool) *domain.Finding {
	searchDir := targetAbs
	if !isDir {
		searchDir = filepath.Dir(targetAbs)
	}
	gitRoot := findNearestGitRoot(searchDir)
	if gitRoot == "" {
		return nil
	}
	state, err := e.getRepoState(ctx, gitRoot)
	if err != nil {
		return &domain.Finding{
			Severity: enum.SeverityError,
			Code:     "git-check-failed",
			RelPath:  doc.RelPath,
			Anchor:   normAnchor,
			Message:  fmt.Sprintf("failed to inspect git repository for %q: %v", normAnchor, err),
		}
	}
	if state.unborn {
		return nil
	}

	relAnchorInGit, err := filepath.Rel(gitRoot, targetAbs)
	if err != nil {
		return nil
	}
	relAnchorSlash := filepath.ToSlash(relAnchorInGit)

	var docRelInGit string
	docSameCleanRepo := false
	if docGitRoot := findNearestGitRoot(filepath.Dir(doc.AbsPath)); docGitRoot == gitRoot {
		if relDoc, rerr := filepath.Rel(gitRoot, doc.AbsPath); rerr == nil {
			docRelInGit = filepath.ToSlash(relDoc)
			docSameCleanRepo = !state.dirtyFiles[docRelInGit]
		}
	}

	baseSHA := e.lookupExplicitCommit(doc, gitRoot)
	explicitSHA := baseSHA != ""
	if baseSHA == "" && docSameCleanRepo && docRelInGit != "" {
		if tip, ok := e.lastCommitTouchingFile(ctx, gitRoot, docRelInGit); ok && tip.sha != "" {
			if doc.VerifiedAt == "" || tip.date <= doc.VerifiedAt {
				baseSHA = tip.sha
			}
		}
	}

	if baseSHA != "" {
		if !e.commitObjectExists(ctx, gitRoot, baseSHA) {
			if explicitSHA && !state.shallow {
				return &domain.Finding{
					Severity: enum.SeveritySuspect,
					Code:     "code-drift",
					RelPath:  doc.RelPath,
					Anchor:   normAnchor,
					Message:  fmt.Sprintf("verified_commit %q for %q not found in git history; re-verify and run `kb stamp`", baseSHA, normAnchor),
				}
			}
		} else {
			commits, rerr := e.commitsInRange(ctx, gitRoot, baseSHA)
			if rerr != nil {
				return &domain.Finding{
					Severity: enum.SeverityError,
					Code:     "git-check-failed",
					RelPath:  doc.RelPath,
					Anchor:   normAnchor,
					Message:  fmt.Sprintf("failed to inspect git range %s..HEAD for %q: %v", shortSHA(baseSHA), normAnchor, rerr),
				}
			}
			var drifted []gitCommitTouch
			for _, c := range commits {
				if state.shallowCommits[c.sha] {
					continue
				}
				if !c.touchesPath(relAnchorSlash) {
					continue
				}
				if docSameCleanRepo && docRelInGit != "" && c.touchesPath(docRelInGit) {
					continue
				}
				drifted = append(drifted, c)
			}
			if len(drifted) > 0 {
				lines := formatCommitLines(drifted)
				return &domain.Finding{
					Severity: enum.SeveritySuspect,
					Code:     "code-drift",
					RelPath:  doc.RelPath,
					Anchor:   normAnchor,
					Commits:  lines,
					Message:  fmt.Sprintf("anchor %q has %d commit(s) since verified commit %s (latest %s %s)", normAnchor, len(drifted), shortSHA(baseSHA), drifted[0].date, drifted[0].short),
				}
			}
			return nil
		}
	}

	if doc.VerifiedAt == "" {
		return nil
	}
	recent, ferr := firstParentTouches(ctx, gitRoot, relAnchorSlash)
	if ferr != nil {
		return &domain.Finding{
			Severity: enum.SeverityError,
			Code:     "git-check-failed",
			RelPath:  doc.RelPath,
			Anchor:   normAnchor,
			Message:  fmt.Sprintf("failed to inspect git history for %q: %v", normAnchor, ferr),
		}
	}
	var afterDate []gitCommitTouch
	for _, c := range recent {
		if state.shallowCommits[c.sha] {
			continue
		}
		if c.date > doc.VerifiedAt {
			afterDate = append(afterDate, c)
		}
	}
	if len(afterDate) > 0 {
		lines := formatCommitLines(afterDate)
		return &domain.Finding{
			Severity: enum.SeveritySuspect,
			Code:     "code-drift",
			RelPath:  doc.RelPath,
			Anchor:   normAnchor,
			Commits:  lines,
			Message:  fmt.Sprintf("anchor %q changed in git on %s (after verified_at %s; run `kb stamp` to lock SHA cursor)", normAnchor, afterDate[0].date, doc.VerifiedAt),
		}
	}
	return nil
}

func (e *driftEngine) lookupExplicitCommit(doc domain.Document, gitRoot string) string {
	if len(doc.VerifiedCommit) == 0 {
		return ""
	}
	if rel, err := filepath.Rel(e.rootAbs, gitRoot); err == nil {
		key := strings.Trim(filepath.ToSlash(rel), "/")
		if key == "" {
			key = "."
		}
		if sha, ok := doc.VerifiedCommit[key]; ok {
			return sha
		}
	}
	return doc.VerifiedCommit["*"]
}

func splitAnchor(anchor string) (string, string) {
	trimmed := strings.TrimSpace(anchor)
	if trimmed == "" {
		return "", ""
	}
	idx := strings.IndexByte(trimmed, '#')
	if idx < 0 {
		return trimmed, ""
	}
	return strings.TrimSpace(trimmed[:idx]), strings.TrimSpace(trimmed[idx+1:])
}
