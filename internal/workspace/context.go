package workspace

import (
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/mdwitr0/kb/internal/config"
	"github.com/mdwitr0/kb/internal/domain"
	"github.com/mdwitr0/kb/internal/enum"
	kberrors "github.com/mdwitr0/kb/internal/errors"
)

const maxContextLocalDocs = 20

type ContextOptions struct {
	StartDir string
	Paths    []string
}

type DriftLog struct {
	SpecRelPath string
	Anchor      string
	VerifiedAt  string
	Commits     []string
}

type PathContext struct {
	ProjectName   string
	RootDir       string
	TargetPaths   []string
	Uncovered     []string
	MatchedDomain []string
	CanonDocs     []domain.Document
	DriftFindings []domain.Finding
	DriftLogs     []DriftLog
	InboxNotes    []string
	ActiveDeltas  []string
	LocalDocs     []DiscoveredDoc
}

func InspectPathContext(ctx context.Context, rootDir string, cfg config.Config, opts ContextOptions) (PathContext, error) {
	rootAbs, err := filepath.Abs(rootDir)
	if err != nil {
		return PathContext{}, err
	}
	startAbs := rootAbs
	if strings.TrimSpace(opts.StartDir) != "" {
		if resolved, serr := filepath.Abs(opts.StartDir); serr == nil {
			startAbs = resolved
		}
	}

	rawPaths := opts.Paths
	if len(rawPaths) == 0 {
		if startAbs != rootAbs && isWithinRoot(rootAbs, startAbs) {
			rawPaths = []string{startAbs}
		} else {
			return PathContext{}, fmt.Errorf("%w: specify at least one target path (e.g. kb context services/billing)", kberrors.ErrInvalidArguments)
		}
	}

	pathSet := make(map[string]bool)
	for _, rp := range rawPaths {
		for _, part := range strings.Split(rp, ",") {
			trimmed := strings.TrimSpace(part)
			if trimmed == "" {
				continue
			}
			relSlash, perr := resolveTargetRelPath(rootAbs, startAbs, trimmed)
			if perr != nil {
				return PathContext{}, perr
			}
			pathSet[relSlash] = true
		}
	}
	if len(pathSet) == 0 {
		return PathContext{}, kberrors.ErrInvalidArguments
	}

	rep := PathContext{
		ProjectName: cfg.Project,
		RootDir:     rootAbs,
		TargetPaths: deduplicateRelPaths(pathSet),
	}

	allDocs, scanFindings := ScanCanon(rootAbs, cfg)
	for _, sf := range scanFindings {
		if sf.Severity == enum.SeverityError {
			rep.DriftFindings = append(rep.DriftFindings, sf)
		}
	}

	domainSet := make(map[string]bool)
	coveredTarget := make(map[string]bool)
	for _, d := range allDocs {
		if d.Status == enum.StatusSuperseded {
			continue
		}
		matchedDoc := false
		for _, anc := range d.Anchors {
			ancPath, _ := splitAnchor(anc)
			if ancPath == "" {
				continue
			}
			normAnc := normalizeAnchorRel(ancPath)
			for _, tp := range rep.TargetPaths {
				if pathsOverlap(tp, normAnc) {
					matchedDoc = true
					coveredTarget[tp] = true
				}
			}
		}
		if matchedDoc {
			rep.CanonDocs = append(rep.CanonDocs, d)
			if d.Domain != "" {
				domainSet[d.Domain] = true
			}
		}
	}

	for _, tp := range rep.TargetPaths {
		if !coveredTarget[tp] {
			rep.Uncovered = append(rep.Uncovered, tp)
		}
	}
	for dom := range domainSet {
		rep.MatchedDomain = append(rep.MatchedDomain, dom)
	}
	sort.Strings(rep.MatchedDomain)

	if len(rep.CanonDocs) > 0 {
		rawFindings := checkDocsMetadataAndAnchors(ctx, rootAbs, cfg, rep.CanonDocs)
		for _, f := range rawFindings {
			if f.Code == "git-check-failed" {
				rep.DriftFindings = append(rep.DriftFindings, f)
				continue
			}
			if f.Code != "code-drift" && !strings.HasPrefix(f.Code, "anchor-") {
				continue
			}
			if findingOverlapsTargets(f, rep.TargetPaths) {
				rep.DriftFindings = append(rep.DriftFindings, f)
			}
		}
		rep.DriftLogs = collectScopedDriftLogs(rep.CanonDocs, rep.DriftFindings)
	}

	rep.InboxNotes = collectPathInboxNotes(rootAbs, cfg, domainSet, rep.TargetPaths)
	rep.ActiveDeltas = collectPathActiveDeltas(rootAbs, cfg, domainSet, rep.TargetPaths)
	rep.LocalDocs = collectPathLocalDocs(ctx, rootAbs, cfg, rep.TargetPaths)

	return rep, nil
}

func FormatPathContext(rep PathContext, ru bool) string {
	var b strings.Builder
	if ru {
		_, _ = fmt.Fprintf(&b, "# Контекст kb для `%s`\n\n", strings.Join(rep.TargetPaths, "`, `"))
		if len(rep.MatchedDomain) > 0 {
			_, _ = fmt.Fprintf(&b, "- Домены в `kb.yaml`: `%s`\n", strings.Join(rep.MatchedDomain, "`, `"))
		}
		if len(rep.Uncovered) > 0 {
			_, _ = fmt.Fprintf(&b, "- Покрытие якорями в `kb/`: НЕ ПОКРЫТ (`%s` пока не привязан ни к одной спеке в `kb/specs/`)\n", strings.Join(rep.Uncovered, "`, `"))
		}
	} else {
		_, _ = fmt.Fprintf(&b, "# kb Context for `%s`\n\n", strings.Join(rep.TargetPaths, "`, `"))
		if len(rep.MatchedDomain) > 0 {
			_, _ = fmt.Fprintf(&b, "- Domains in `kb.yaml`: `%s`\n", strings.Join(rep.MatchedDomain, "`, `"))
		}
		if len(rep.Uncovered) > 0 {
			_, _ = fmt.Fprintf(&b, "- Anchor coverage in `kb/`: UNCOVERED (`%s` has no anchoring spec in `kb/specs/` yet)\n", strings.Join(rep.Uncovered, "`, `"))
		}
	}

	if len(rep.CanonDocs) > 0 {
		if ru {
			_, _ = fmt.Fprintf(&b, "- Покрывающие документы в корневом `kb/` (%d — приоритет над локальными доками):\n", len(rep.CanonDocs))
		} else {
			_, _ = fmt.Fprintf(&b, "- Governing docs in root `kb/` (%d — override stale local docs):\n", len(rep.CanonDocs))
		}
		for _, d := range rep.CanonDocs {
			ver := d.VerifiedAt
			if ver == "" {
				ver = "n/a"
			}
			_, _ = fmt.Fprintf(&b, "  - `%s` (%s/%s, verified_at: %s) — %s\n", d.RelPath, d.Domain, d.Kind, ver, d.Title)
		}
	}

	if len(rep.DriftFindings) > 0 {
		if ru {
			_, _ = fmt.Fprintf(&b, "- Дрейф кода и проблемы якорей по этому пути (%d — проверь код коммитов, спека могла отстать!):\n", len(rep.DriftFindings))
		} else {
			_, _ = fmt.Fprintf(&b, "- Code drift & anchor issues on this path (%d — verify recent commits, spec may lag behind code!):\n", len(rep.DriftFindings))
		}
		for _, f := range rep.DriftFindings {
			_, _ = fmt.Fprintf(&b, "  - `[%s] %s` %s: %s\n", f.Severity, f.Code, f.RelPath, f.Message)
		}
		for _, dl := range rep.DriftLogs {
			sinceLabel := dl.VerifiedAt
			if sinceLabel == "" {
				sinceLabel = "verified_commit"
			}
			_, _ = fmt.Fprintf(&b, "  - Commits in `%s` (since `%s`):\n", dl.Anchor, sinceLabel)
			for _, c := range dl.Commits {
				_, _ = fmt.Fprintf(&b, "    - `%s`\n", c)
			}
		}
	} else if len(rep.CanonDocs) > 0 {
		if ru {
			b.WriteString("- Сверка с Git (`code-drift`): чисто (коммитов новее `verified_at` и битых символов по этому пути нет).\n")
		} else {
			b.WriteString("- Git drift check (`code-drift`): clean (0 commits newer than `verified_at`, 0 missing symbols on this path).\n")
		}
	}

	if len(rep.InboxNotes) > 0 {
		if ru {
			_, _ = fmt.Fprintf(&b, "- Заметки в `kb/inbox.md` (%d):\n", len(rep.InboxNotes))
		} else {
			_, _ = fmt.Fprintf(&b, "- Unmerged `kb/inbox.md` notes (%d):\n", len(rep.InboxNotes))
		}
		for _, n := range rep.InboxNotes {
			_, _ = fmt.Fprintf(&b, "  - %s\n", n)
		}
	}

	if len(rep.ActiveDeltas) > 0 {
		if ru {
			_, _ = fmt.Fprintf(&b, "- Открытые дельта-спеки в `changes/` (%d): `%s`\n", len(rep.ActiveDeltas), strings.Join(rep.ActiveDeltas, "`, `"))
		} else {
			_, _ = fmt.Fprintf(&b, "- Open delta specs in `changes/` (%d): `%s`\n", len(rep.ActiveDeltas), strings.Join(rep.ActiveDeltas, "`, `"))
		}
	}

	if len(rep.LocalDocs) > 0 {
		limit := len(rep.LocalDocs)
		if limit > maxContextLocalDocs {
			limit = maxContextLocalDocs
		}
		if ru {
			_, _ = fmt.Fprintf(&b, "- Локальные `.md` внутри пути (%d):\n", len(rep.LocalDocs))
		} else {
			_, _ = fmt.Fprintf(&b, "- Local `.md` files inside path (%d):\n", len(rep.LocalDocs))
		}
		for _, d := range rep.LocalDocs[:limit] {
			if d.Title != "" {
				_, _ = fmt.Fprintf(&b, "  - `%s` (%d B) — %s\n", d.RelPath, d.SizeBytes, d.Title)
			} else {
				_, _ = fmt.Fprintf(&b, "  - `%s` (%d B)\n", d.RelPath, d.SizeBytes)
			}
		}
		if len(rep.LocalDocs) > limit {
			_, _ = fmt.Fprintf(&b, "  - ... +%d more\n", len(rep.LocalDocs)-limit)
		}
	}
	return b.String()
}
