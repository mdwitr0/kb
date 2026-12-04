package workspace

import (
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/mdwitr0/kb/internal/config"
	"github.com/mdwitr0/kb/internal/domain"
	"github.com/mdwitr0/kb/internal/enum"
	"github.com/mdwitr0/kb/internal/parser"
)

const DefaultSearchLimit = 8

type SearchOptions struct {
	Query          string
	Domain         string
	IncludeArchive bool
	Limit          int
}

func Search(rootDir string, cfg config.Config, opts SearchOptions) ([]domain.Match, []domain.Finding) {
	query := strings.TrimSpace(opts.Query)
	if query == "" {
		return nil, nil
	}
	limit := opts.Limit
	if limit <= 0 {
		limit = DefaultSearchLimit
	}

	var glossaryRaw string
	if cfg.GlossaryFile != "" {
		if raw, err := os.ReadFile(filepath.Join(rootDir, filepath.FromSlash(cfg.GlossaryFile))); err == nil {
			glossaryRaw = string(raw)
		}
	}

	concepts := parser.ExpandQueryTerms(query, cfg.Synonyms, glossaryRaw)
	if len(concepts) == 0 {
		return nil, nil
	}

	docs, findings := ScanCanon(rootDir, cfg)
	var pool []domain.Document
	for _, d := range docs {
		if d.Status != enum.StatusActive {
			continue
		}
		if opts.Domain != "" && d.Domain != opts.Domain {
			continue
		}
		pool = append(pool, d)
	}

	if opts.IncludeArchive {
		archDocs, archFindings := ScanArchive(rootDir, cfg)
		findings = append(findings, archFindings...)
		for _, d := range archDocs {
			if opts.Domain != "" && d.Domain != opts.Domain {
				continue
			}
			pool = append(pool, d)
		}
	}

	var matches []domain.Match
	queryLower := strings.ToLower(strings.ReplaceAll(query, "ё", "е"))

	for _, doc := range pool {
		domTriggers := ""
		if dcfg, ok := cfg.DomainByID(doc.Domain); ok {
			domTriggers = strings.Join(dcfg.Triggers, " ") + " " + dcfg.Title
		}
		metaText := strings.Join([]string{
			doc.Title,
			doc.Description,
			doc.RelPath,
			strings.Join(doc.Triggers, " "),
			domTriggers,
		}, " ")
		metaTokens := tokenSet(metaText)

		sections := doc.Sections
		if len(sections) == 0 {
			sections = []domain.Section{{
				Heading:   doc.Title,
				StartLine: 1,
				EndLine:   1,
				Body:      doc.Description,
			}}
		}

		var bestForDoc []domain.Match
		for _, sec := range sections {
			headTokens := tokenSet(sec.Heading)
			bodyFreq, bodyLen := tokenFreq(sec.Body)

			matchedConcepts := 0
			score := 0.0

			for _, group := range concepts {
				conceptBest := 0.0
				for _, term := range group {
					termScore := 0.0
					if _, ok := metaTokens[term]; ok {
						termScore += 3.5
					}
					if _, ok := headTokens[term]; ok {
						termScore += 3.0
					}
					if tf := bodyFreq[term]; tf > 0 {
						normLen := 1.0 + float64(bodyLen)/150.0
						bm := (float64(tf) * 2.2) / (float64(tf) + 1.2*normLen)
						termScore += bm * 2.5
					}
					if termScore > conceptBest {
						conceptBest = termScore
					}
				}
				if conceptBest > 0 {
					matchedConcepts++
					score += conceptBest
				}
			}

			if matchedConcepts == 0 {
				continue
			}

			secLower := strings.ToLower(strings.ReplaceAll(sec.Heading+"\n"+sec.Body, "ё", "е"))
			if len([]rune(queryLower)) >= 3 && strings.Contains(secLower, queryLower) {
				score += 4.0
			}

			coverage := float64(matchedConcepts) / float64(len(concepts))
			score *= (0.5 + 0.5*coverage)
			if doc.Domain != "archive" {
				score *= 1.15
			}
			score = math.Round(score*100) / 100

			bestForDoc = append(bestForDoc, domain.Match{
				RelPath:   doc.RelPath,
				Domain:    doc.Domain,
				Kind:      doc.Kind,
				Title:     doc.Title,
				Heading:   sec.Heading,
				StartLine: sec.StartLine,
				EndLine:   sec.EndLine,
				Score:     score,
				Snippet:   buildSnippet(sec.Body, doc.Description, concepts),
			})
		}

		sort.Slice(bestForDoc, func(i, j int) bool {
			if bestForDoc[i].Score != bestForDoc[j].Score {
				return bestForDoc[i].Score > bestForDoc[j].Score
			}
			return bestForDoc[i].StartLine < bestForDoc[j].StartLine
		})
		if len(bestForDoc) > 2 {
			bestForDoc = bestForDoc[:2]
		}
		matches = append(matches, bestForDoc...)
	}

	sort.Slice(matches, func(i, j int) bool {
		if matches[i].Score != matches[j].Score {
			return matches[i].Score > matches[j].Score
		}
		if matches[i].RelPath != matches[j].RelPath {
			return matches[i].RelPath < matches[j].RelPath
		}
		return matches[i].StartLine < matches[j].StartLine
	})

	if len(matches) > limit {
		matches = matches[:limit]
	}
	return matches, findings
}

func tokenSet(text string) map[string]struct{} {
	toks := parser.Tokenize(text)
	set := make(map[string]struct{}, len(toks))
	for _, t := range toks {
		set[t] = struct{}{}
	}
	return set
}

func tokenFreq(text string) (map[string]int, int) {
	words := strings.Fields(text)
	freq := make(map[string]int, len(words))
	for _, w := range words {
		for _, tok := range parser.Tokenize(w) {
			freq[tok]++
		}
	}
	return freq, len(words)
}

func buildSnippet(body string, fallbackDesc string, concepts [][]string) string {
	flatTerms := make(map[string]struct{})
	for _, g := range concepts {
		for _, t := range g {
			flatTerms[t] = struct{}{}
		}
	}

	lines := strings.Split(strings.TrimSpace(body), "\n")
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "```") {
			continue
		}
		for _, tok := range parser.Tokenize(trimmed) {
			if _, ok := flatTerms[tok]; ok {
				return truncateRunes(trimmed, 160)
			}
		}
	}
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed != "" && !strings.HasPrefix(trimmed, "```") {
			return truncateRunes(trimmed, 160)
		}
	}
	return truncateRunes(strings.TrimSpace(fallbackDesc), 160)
}

func truncateRunes(s string, maxLen int) string {
	r := []rune(s)
	if len(r) <= maxLen {
		return s
	}
	return string(r[:maxLen-3]) + "..."
}
