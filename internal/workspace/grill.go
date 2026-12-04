package workspace

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/mdwitr0/kb/internal/config"
	"github.com/mdwitr0/kb/internal/domain"
	"github.com/mdwitr0/kb/internal/enum"
	kberrors "github.com/mdwitr0/kb/internal/errors"
	"github.com/mdwitr0/kb/internal/parser"
)

const (
	maxGrillWalkDepth   = 4
	maxGrillCodeFiles   = 250
	maxGrillListedFiles = 40
	maxGrillListedDocs  = 20
	maxGrillGitCommits  = 5
)

type GrillOptions struct {
	StartDir string
	Target   string
	DomainID string
	Paths    []string
}

type DriftLog struct {
	SpecRelPath string
	Anchor      string
	VerifiedAt  string
	Commits     []string
}

type GrillAudit struct {
	ProjectName   string
	RootDir       string
	TargetLabel   string
	SuggestedSlug string
	MatchedDomain string
	IsNewDomain   bool
	FocusPaths    []string
	CanonDocs     []domain.Document
	LocalDocs     []DiscoveredDoc
	CodeFiles     []string
	CodeBytes     int64
	DocBytes      int64
	DriftFindings []domain.Finding
	DriftLogs     []DriftLog
	InboxMatches  []string
	ActiveDeltas  []string
}

func (a GrillAudit) EstimatedReadTokens() int {
	codeSample := a.CodeBytes
	const maxSampledCodeBytes = 160 * 1024
	if codeSample > maxSampledCodeBytes {
		codeSample = maxSampledCodeBytes
	}
	total := a.DocBytes + codeSample
	if total <= 0 {
		return 2000
	}
	return int(total*2/7) + 2000
}

func InspectForGrill(ctx context.Context, rootDir string, cfg config.Config, opts GrillOptions) (GrillAudit, error) {
	rootAbs, err := filepath.Abs(rootDir)
	if err != nil {
		return GrillAudit{}, err
	}
	startAbs := rootAbs
	if strings.TrimSpace(opts.StartDir) != "" {
		if resolved, serr := filepath.Abs(opts.StartDir); serr == nil {
			startAbs = resolved
		}
	}

	target := strings.TrimSpace(opts.Target)
	explicitDom := strings.ToLower(strings.TrimSpace(opts.DomainID))
	if explicitDom != "" && !cfg.HasDomain(explicitDom) {
		return GrillAudit{}, fmt.Errorf("%w: domain %q not found in kb.yaml", kberrors.ErrDomainNotFound, explicitDom)
	}

	audit := GrillAudit{
		ProjectName: cfg.Project,
		RootDir:     rootAbs,
		TargetLabel: target,
	}

	focusSet := make(map[string]bool)
	addFocusPath := func(relSlash string) {
		relSlash = strings.Trim(filepath.ToSlash(relSlash), "/")
		if relSlash == "" || relSlash == "." {
			return
		}
		kbPrefix := strings.Trim(filepath.ToSlash(cfg.KBDir), "/")
		archPrefix := strings.Trim(filepath.ToSlash(cfg.ArchiveDir), "/")
		chgPrefix := strings.Trim(filepath.ToSlash(cfg.ChangesDir), "/")
		if relSlash == kbPrefix || strings.HasPrefix(relSlash, kbPrefix+"/") ||
			relSlash == archPrefix || strings.HasPrefix(relSlash, archPrefix+"/") ||
			relSlash == chgPrefix || strings.HasPrefix(relSlash, chgPrefix+"/") {
			return
		}
		abs := filepath.Join(rootAbs, filepath.FromSlash(relSlash))
		if !isWithinRoot(rootAbs, abs) {
			return
		}
		if _, statErr := os.Stat(abs); statErr == nil {
			focusSet[relSlash] = true
		}
	}

	explicitFocus := false
	for _, rawP := range opts.Paths {
		for _, part := range strings.Split(rawP, ",") {
			p := strings.TrimSpace(part)
			if p == "" {
				continue
			}
			relSlash, perr := resolveSafeFocusRel(rootAbs, startAbs, p)
			if perr != nil {
				return GrillAudit{}, perr
			}
			addFocusPath(relSlash)
			explicitFocus = true
		}
	}

	slugCandidate := sanitizeSlug(target)
	if target != "" && len(opts.Paths) == 0 && (slugCandidate == "" || !cfg.HasDomain(slugCandidate)) {
		if relSlash, perr := resolveExistingFocusRel(rootAbs, startAbs, target); perr == nil && relSlash != "" {
			addFocusPath(relSlash)
			explicitFocus = true
		}
	}

	if explicitDom != "" {
		audit.MatchedDomain = explicitDom
		audit.SuggestedSlug = explicitDom
	} else if slugCandidate != "" && cfg.HasDomain(slugCandidate) {
		audit.MatchedDomain = slugCandidate
		audit.SuggestedSlug = slugCandidate
	} else if target != "" {
		if matched := matchDomainByKeyword(rootAbs, cfg, target); matched != "" {
			audit.MatchedDomain = matched
			audit.SuggestedSlug = matched
		} else if slugCandidate != "" {
			audit.SuggestedSlug = slugCandidate
			audit.IsNewDomain = true
		} else {
			audit.SuggestedSlug = fallbackASCIISlug(rootAbs, cfg, target)
			audit.IsNewDomain = true
		}
	}

	if startAbs != rootAbs && isWithinRoot(rootAbs, startAbs) && len(focusSet) == 0 && audit.MatchedDomain == "" && target == "" {
		if rel, rerr := filepath.Rel(rootAbs, startAbs); rerr == nil && rel != "." {
			relSlash := filepath.ToSlash(rel)
			addFocusPath(relSlash)
			audit.TargetLabel = relSlash
			audit.SuggestedSlug = sanitizeSlug(filepath.Base(relSlash))
		}
	}
	if audit.TargetLabel == "" {
		switch {
		case audit.MatchedDomain != "":
			audit.TargetLabel = audit.MatchedDomain
		case len(focusSet) > 0:
			for k := range focusSet {
				audit.TargetLabel = k
				break
			}
		default:
			audit.TargetLabel = cfg.Project
		}
	}
	if audit.SuggestedSlug == "" {
		audit.SuggestedSlug = sanitizeSlug(audit.TargetLabel)
		if audit.SuggestedSlug == "" {
			audit.SuggestedSlug = "clarify"
		}
	}

	allDocs, scanFindings := ScanCanon(rootAbs, cfg)
	for _, sf := range scanFindings {
		if sf.Severity == enum.SeverityError {
			audit.DriftFindings = append(audit.DriftFindings, sf)
		}
	}
	seenCanon := make(map[string]bool)
	appendCanon := func(d domain.Document) {
		if d.Status == enum.StatusSuperseded || seenCanon[d.RelPath] {
			return
		}
		seenCanon[d.RelPath] = true
		audit.CanonDocs = append(audit.CanonDocs, d)
		audit.DocBytes += d.SizeBytes
		if !explicitFocus {
			for _, anc := range d.Anchors {
				ancPath, _ := splitAnchor(anc)
				if ancPath == "" {
					continue
				}
				ancAbs := filepath.Join(rootAbs, filepath.FromSlash(ancPath))
				if info, serr := os.Stat(ancAbs); serr == nil && !info.IsDir() {
					parent := filepath.ToSlash(filepath.Dir(filepath.FromSlash(ancPath)))
					if parent != "." && parent != "" {
						addFocusPath(parent)
						continue
					}
				}
				addFocusPath(ancPath)
			}
		}
	}

	if audit.MatchedDomain != "" {
		for _, d := range allDocs {
			if d.Domain == audit.MatchedDomain {
				appendCanon(d)
			}
		}
	}
	searchQuery := strings.TrimSpace(target + " " + audit.MatchedDomain)
	if searchQuery != "" {
		matches, _ := Search(rootAbs, cfg, SearchOptions{Query: searchQuery, Limit: 6})
		byPath := make(map[string]domain.Document, len(allDocs))
		for _, d := range allDocs {
			byPath[d.RelPath] = d
		}
		for _, m := range matches {
			if d, ok := byPath[m.RelPath]; ok {
				appendCanon(d)
			}
		}
		if !explicitFocus && (len(focusSet) == 0 || audit.IsNewDomain) {
			for _, dirRel := range discoverKeywordDirs(ctx, rootAbs, cfg, searchQuery) {
				addFocusPath(dirRel)
			}
		}
	}
	if len(focusSet) == 0 && startAbs != rootAbs && isWithinRoot(rootAbs, startAbs) {
		if rel, rerr := filepath.Rel(rootAbs, startAbs); rerr == nil && rel != "." {
			addFocusPath(filepath.ToSlash(rel))
		}
	}

	audit.FocusPaths = deduplicateFocusPaths(focusSet)

	if len(audit.CanonDocs) > 0 {
		findings := checkDocsMetadataAndAnchors(ctx, rootAbs, cfg, audit.CanonDocs)
		for _, f := range findings {
			if f.Code == "code-drift" || f.Code == "git-check-failed" || strings.HasPrefix(f.Code, "anchor-") {
				audit.DriftFindings = append(audit.DriftFindings, f)
			}
		}
		audit.DriftLogs = collectDriftLogs(ctx, rootAbs, audit.CanonDocs, audit.DriftFindings)
	}

	collectScopedFiles(ctx, rootAbs, cfg, searchQuery, &audit)
	audit.InboxMatches = collectInboxMatches(rootAbs, cfg, audit.MatchedDomain, searchQuery)
	audit.ActiveDeltas = collectActiveDeltas(rootAbs, cfg, audit.MatchedDomain, searchQuery)

	return audit, nil
}

func resolveSafeFocusRel(rootAbs string, startAbs string, rawPath string) (string, error) {
	cleaned := filepath.Clean(filepath.FromSlash(rawPath))
	if filepath.IsAbs(cleaned) {
		if !isWithinRoot(rootAbs, cleaned) {
			return "", fmt.Errorf("%w: path %q escapes project root", kberrors.ErrInvalidArguments, rawPath)
		}
		if _, serr := os.Stat(cleaned); serr != nil {
			return "", fmt.Errorf("%w: path %q does not exist", kberrors.ErrInvalidArguments, rawPath)
		}
		rel, err := filepath.Rel(rootAbs, cleaned)
		if err != nil {
			return "", err
		}
		return filepath.ToSlash(rel), nil
	}

	candStart := filepath.Join(startAbs, cleaned)
	if isWithinRoot(rootAbs, candStart) {
		if _, err := os.Stat(candStart); err == nil {
			if rel, rerr := filepath.Rel(rootAbs, candStart); rerr == nil {
				return filepath.ToSlash(rel), nil
			}
		}
	}

	candRoot := filepath.Join(rootAbs, cleaned)
	if !isWithinRoot(rootAbs, candRoot) {
		return "", fmt.Errorf("%w: path %q escapes project root", kberrors.ErrInvalidArguments, rawPath)
	}
	if _, err := os.Stat(candRoot); err != nil {
		return "", fmt.Errorf("%w: path %q does not exist", kberrors.ErrInvalidArguments, rawPath)
	}
	rel, err := filepath.Rel(rootAbs, candRoot)
	if err != nil {
		return "", err
	}
	return filepath.ToSlash(rel), nil
}

func resolveExistingFocusRel(rootAbs string, startAbs string, raw string) (string, error) {
	if strings.ContainsAny(raw, " \t\n") {
		return "", kberrors.ErrInvalidArguments
	}
	return resolveSafeFocusRel(rootAbs, startAbs, raw)
}

func matchDomainByKeyword(rootAbs string, cfg config.Config, query string) string {
	qTerms := expandedTermSet(rootAbs, cfg, query)
	if len(qTerms) == 0 {
		return ""
	}
	bestID := ""
	bestHits := 0
	for _, d := range cfg.Domains {
		docTerms := tokenSet(d.ID + " " + d.Title + " " + strings.Join(d.Triggers, " "))
		hits := 0
		for qt := range qTerms {
			if _, ok := docTerms[qt]; ok {
				hits++
			}
		}
		if hits > bestHits {
			bestHits = hits
			bestID = d.ID
		}
	}
	return bestID
}

func expandedTermSet(rootAbs string, cfg config.Config, query string) map[string]struct{} {
	var glossaryRaw string
	if cfg.GlossaryFile != "" {
		if raw, err := os.ReadFile(filepath.Join(rootAbs, filepath.FromSlash(cfg.GlossaryFile))); err == nil {
			glossaryRaw = string(raw)
		}
	}
	concepts := parser.ExpandQueryTerms(query, cfg.Synonyms, glossaryRaw)
	out := make(map[string]struct{}, len(concepts)*2)
	for _, grp := range concepts {
		for _, t := range grp {
			out[t] = struct{}{}
		}
	}
	return out
}

func fallbackASCIISlug(rootAbs string, cfg config.Config, query string) string {
	qTerms := expandedTermSet(rootAbs, cfg, query)
	// Prefer exact raw ASCII words from matching synonym groups (e.g. "billing" instead of stemmed "bill")
	for _, group := range cfg.Synonyms {
		groupMatched := false
		for _, item := range group {
			for k := range tokenSet(item) {
				if _, ok := qTerms[k]; ok {
					groupMatched = true
					break
				}
			}
			if groupMatched {
				break
			}
		}
		if groupMatched {
			for _, item := range group {
				if s := sanitizeSlug(item); len(s) >= 2 && s == strings.ToLower(strings.TrimSpace(item)) {
					return s
				}
			}
		}
	}
	var candidates []string
	for t := range qTerms {
		if s := sanitizeSlug(t); len(s) >= 2 {
			candidates = append(candidates, s)
		}
	}
	sort.Strings(candidates)
	if len(candidates) > 0 {
		return candidates[0]
	}
	return "clarify"
}
