package parser

import (
	"errors"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/mdwitr0/kb/internal/domain"
	"github.com/mdwitr0/kb/internal/enum"
	kberrors "github.com/mdwitr0/kb/internal/errors"
)

type rawFrontmatter struct {
	Title        string   `yaml:"title"`
	Name         string   `yaml:"name"`
	Description  string   `yaml:"description"`
	Domain       string   `yaml:"domain"`
	Kind         string   `yaml:"kind"`
	Status       string   `yaml:"status"`
	SupersededBy string   `yaml:"superseded_by"`
	Triggers     []string `yaml:"triggers"`
	Anchors        []string `yaml:"anchors"`
	VerifiedAt     any      `yaml:"verified_at"`
	VerifiedCommit any      `yaml:"verified_commit"`
}

type DeltaMeta struct {
	Slug       string
	Domain     string
	TargetSpec string
	CreatedAt  string
}

type rawDeltaFrontmatter struct {
	Slug       string `yaml:"slug"`
	Domain     string `yaml:"domain"`
	TargetSpec string `yaml:"target_spec"`
	CreatedAt  any    `yaml:"created_at"`
}

type ParsedDoc struct {
	HasFrontmatter bool
	Title          string
	Description    string
	Domain         string
	Kind           enum.Kind
	Status         enum.Status
	SupersededBy   string
	Triggers       []string
	Anchors        []string
	VerifiedAt     string
	VerifiedCommit map[string]string
	Sections       []domain.Section
}

func ParseMarkdown(relPath string, raw string) (ParsedDoc, error) {
	lines := normalizeLines(raw)
	fmBlock, bodyStartLine, hasFM, err := splitFrontmatterLines(lines)
	if err != nil {
		return ParsedDoc{}, err
	}

	var out ParsedDoc
	if hasFM {
		var fm rawFrontmatter
		if err := yaml.Unmarshal([]byte(fmBlock), &fm); err != nil {
			return ParsedDoc{}, errors.Join(kberrors.ErrFrontmatter, err)
		}
		out.HasFrontmatter = true
		out.Title = strings.TrimSpace(fm.Title)
		if out.Title == "" {
			out.Title = strings.TrimSpace(fm.Name)
		}
		out.Description = strings.TrimSpace(fm.Description)
		out.Domain = strings.TrimSpace(fm.Domain)
		if k, ok := enum.ParseKind(strings.TrimSpace(fm.Kind)); ok {
			out.Kind = k
		} else if strings.TrimSpace(fm.Kind) != "" {
			return ParsedDoc{}, kberrors.ErrFrontmatter
		}
		if st, ok := enum.ParseStatus(strings.TrimSpace(fm.Status)); ok {
			out.Status = st
		} else if strings.TrimSpace(fm.Status) != "" {
			return ParsedDoc{}, kberrors.ErrFrontmatter
		}
		out.SupersededBy = strings.TrimSpace(fm.SupersededBy)
		out.Triggers = cleanSlice(fm.Triggers)
		out.Anchors = cleanSlice(fm.Anchors)
		verifiedAt, err := NormalizeDateValue(fm.VerifiedAt)
		if err != nil {
			return ParsedDoc{}, err
		}
		out.VerifiedAt = verifiedAt
		verifiedCommit, err := NormalizeCommitMap(fm.VerifiedCommit)
		if err != nil {
			return ParsedDoc{}, err
		}
		out.VerifiedCommit = verifiedCommit
	}

	sections, firstH1 := extractSections(lines, bodyStartLine)
	out.Sections = sections
	if out.Title == "" {
		if firstH1 != "" {
			out.Title = firstH1
		} else {
			base := filepath.Base(relPath)
			out.Title = strings.TrimSuffix(base, filepath.Ext(base))
		}
	}
	if out.Status == "" {
		out.Status = enum.StatusActive
	}
	return out, nil
}

func ParseMarkdownLenient(relPath string, raw string) ParsedDoc {
	if parsed, err := ParseMarkdown(relPath, raw); err == nil {
		return parsed
	}
	lines := normalizeLines(raw)
	bodyStart := 1
	if len(lines) > 0 && strings.TrimSpace(lines[0]) == "---" {
		for i := 1; i < len(lines); i++ {
			t := strings.TrimSpace(lines[i])
			if t == "---" || t == "..." {
				bodyStart = i + 2
				break
			}
		}
	}
	sections, firstH1 := extractSections(lines, bodyStart)
	title := firstH1
	if title == "" {
		base := filepath.Base(relPath)
		title = strings.TrimSuffix(base, filepath.Ext(base))
	}
	return ParsedDoc{
		Title:    title,
		Status:   enum.StatusActive,
		Sections: sections,
	}
}

func ParseDeltaMeta(raw string) (DeltaMeta, error) {
	lines := normalizeLines(raw)
	fmBlock, _, hasFM, err := splitFrontmatterLines(lines)
	if err != nil || !hasFM {
		return DeltaMeta{}, kberrors.ErrFrontmatter
	}
	var fm rawDeltaFrontmatter
	if err := yaml.Unmarshal([]byte(fmBlock), &fm); err != nil {
		return DeltaMeta{}, errors.Join(kberrors.ErrFrontmatter, err)
	}
	createdAt, err := NormalizeDateValue(fm.CreatedAt)
	if err != nil {
		return DeltaMeta{}, err
	}
	return DeltaMeta{
		Slug:       strings.TrimSpace(fm.Slug),
		Domain:     strings.TrimSpace(fm.Domain),
		TargetSpec: strings.TrimSpace(fm.TargetSpec),
		CreatedAt:  createdAt,
	}, nil
}

var commitSHARe = regexp.MustCompile(`^[0-9a-fA-F]{7,64}$`)

func NormalizeCommitMap(val any) (map[string]string, error) {
	if val == nil {
		return nil, nil
	}
	switch v := val.(type) {
	case string:
		s := strings.ToLower(strings.TrimSpace(v))
		if s == "" {
			return nil, nil
		}
		if !commitSHARe.MatchString(s) {
			return nil, kberrors.ErrFrontmatter
		}
		return map[string]string{"*": s}, nil
	case map[string]any:
		out := make(map[string]string, len(v))
		for k, rawVal := range v {
			key := strings.Trim(filepath.ToSlash(filepath.Clean(filepath.FromSlash(strings.TrimSpace(k)))), "/")
			if key == "" {
				key = "."
			}
			strVal, ok := rawVal.(string)
			if !ok {
				return nil, kberrors.ErrFrontmatter
			}
			sha := strings.ToLower(strings.TrimSpace(strVal))
			if !commitSHARe.MatchString(sha) {
				return nil, kberrors.ErrFrontmatter
			}
			out[key] = sha
		}
		if len(out) == 0 {
			return nil, nil
		}
		return out, nil
	default:
		return nil, kberrors.ErrFrontmatter
	}
}

func NormalizeDateValue(val any) (string, error) {
	if val == nil {
		return "", nil
	}
	switch v := val.(type) {
	case time.Time:
		return v.Format(time.DateOnly), nil
	case string:
		s := strings.TrimSpace(v)
		if s == "" {
			return "", nil
		}
		parsed, err := time.Parse(time.DateOnly, s)
		if err != nil {
			return "", errors.Join(kberrors.ErrFrontmatter, err)
		}
		return parsed.Format(time.DateOnly), nil
	default:
		return "", kberrors.ErrFrontmatter
	}
}

func normalizeLines(raw string) []string {
	trimmedBOM := strings.TrimPrefix(raw, "\uFEFF")
	normalized := strings.ReplaceAll(trimmedBOM, "\r\n", "\n")
	return strings.Split(normalized, "\n")
}

func splitFrontmatterLines(lines []string) (string, int, bool, error) {
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		return "", 1, false, nil
	}
	endIdx := -1
	for i := 1; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		if trimmed == "---" || trimmed == "..." {
			endIdx = i
			break
		}
	}
	if endIdx == -1 {
		return "", 1, false, kberrors.ErrFrontmatter
	}
	return strings.Join(lines[1:endIdx], "\n"), endIdx + 2, true, nil
}

func extractSections(lines []string, startLine int) ([]domain.Section, string) {
	if startLine > len(lines) {
		return nil, ""
	}
	var (
		sections    []domain.Section
		firstH1     string
		inFence     bool
		fenceMarker string
	)

	curHeading := "Overview"
	curStart := startLine
	var curLines []string

	flush := func(endLine int) {
		body := strings.TrimSpace(strings.Join(curLines, "\n"))
		if body == "" && curHeading == "Overview" && len(sections) == 0 {
			return
		}
		if endLine < curStart {
			endLine = curStart
		}
		sections = append(sections, domain.Section{
			Heading:   curHeading,
			StartLine: curStart,
			EndLine:   endLine,
			Body:      body,
		})
	}

	for idx := startLine - 1; idx < len(lines); idx++ {
		lineNo := idx + 1
		line := lines[idx]
		trimmed := strings.TrimSpace(line)

		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			marker := trimmed[:3]
			if !inFence {
				inFence = true
				fenceMarker = marker
			} else if marker == fenceMarker {
				inFence = false
				fenceMarker = ""
			}
			curLines = append(curLines, line)
			continue
		}

		if !inFence && strings.HasPrefix(trimmed, "#") {
			level, heading := parseHeading(trimmed)
			if level == 1 && firstH1 == "" && heading != "" {
				firstH1 = heading
			}
			if (level == 1 || level == 2) && heading != "" {
				if len(curLines) > 0 || len(sections) > 0 {
					flush(lineNo - 1)
				}
				curHeading = heading
				curStart = lineNo
				curLines = nil
				continue
			}
		}

		curLines = append(curLines, line)
	}

	flush(len(lines))
	return sections, firstH1
}

func parseHeading(trimmed string) (int, string) {
	level := 0
	for level < len(trimmed) && trimmed[level] == '#' {
		level++
	}
	if level == 0 || level > 6 {
		return 0, ""
	}
	if level < len(trimmed) && trimmed[level] != ' ' && trimmed[level] != '\t' {
		return 0, ""
	}
	return level, strings.TrimSpace(trimmed[level:])
}

func cleanSlice(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, 0, len(in))
	seen := make(map[string]struct{}, len(in))
	for _, item := range in {
		s := strings.TrimSpace(item)
		if s == "" {
			continue
		}
		if _, exists := seen[s]; exists {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}
