package parser_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mdwitr0/kb/internal/enum"
	kberrors "github.com/mdwitr0/kb/internal/errors"
	"github.com/mdwitr0/kb/internal/parser"
)

func TestParseMarkdown(t *testing.T) {
	tests := []struct {
		name      string
		relPath   string
		raw       string
		wantTitle string
		wantKind  enum.Kind
		wantSecs  int
		wantErr   error
	}{
		{
			name:    "valid frontmatter with UTF-8 BOM and fenced code comments ignored as headings",
			relPath: "kb/specs/billing.md",
			raw: "\uFEFF" + `---
title: Биллинг
domain: billing
kind: spec
status: active
triggers: [stripe, webhook]
anchors: ["billing-core/cmd"]
verified_at: 2026-12-03
---

# Биллинг

Вводный текст.

` + "```bash\n# comment inside code fence must not split section\necho ok\n```" + `

## Вебхуки оплаты

Правила приёма.
`,
			wantTitle: "Биллинг",
			wantKind:  enum.KindSpec,
			wantSecs:  2,
		},
		{
			name:      "external doc without frontmatter extracts H1",
			relPath:   "docs/vault.md",
			raw:       "# Хранилище секретов Vault\n\nТекст документа.\n",
			wantTitle: "Хранилище секретов Vault",
			wantSecs:  1,
		},
		{
			name:    "unclosed frontmatter returns ErrFrontmatter",
			relPath: "kb/specs/broken.md",
			raw:     "---\ntitle: Broken\n# Missing closing fence\n",
			wantErr: kberrors.ErrFrontmatter,
		},
		{
			name:    "invalid kind returns ErrFrontmatter",
			relPath: "kb/specs/badkind.md",
			raw:     "---\ntitle: Bad\nkind: unknown\n---\n# Text\n",
			wantErr: kberrors.ErrFrontmatter,
		},
		{
			name:    "invalid verified_at date returns ErrFrontmatter",
			relPath: "kb/specs/baddate.md",
			raw:     "---\ntitle: Bad\nverified_at: 03-12-2026\n---\n# Text\n",
			wantErr: kberrors.ErrFrontmatter,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parser.ParseMarkdown(tt.relPath, tt.raw)
			if tt.wantErr != nil {
				assert.ErrorIs(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantTitle, got.Title)
			assert.Equal(t, tt.wantKind, got.Kind)
			assert.Len(t, got.Sections, tt.wantSecs)
		})
	}
}

func TestParseDeltaMeta(t *testing.T) {
	valid := "---\nslug: fix-1\ndomain: ads\ntarget_spec: kb/specs/ads.md\ncreated_at: 2026-12-03\n...\n# Body\n"
	meta, err := parser.ParseDeltaMeta(valid)
	require.NoError(t, err)
	assert.Equal(t, "fix-1", meta.Slug)
	assert.Equal(t, "2026-12-03", meta.CreatedAt)

	invalidDate := "---\nslug: fix-1\ncreated_at: 03-12-2026\n---\n# Body\n"
	_, err = parser.ParseDeltaMeta(invalidDate)
	assert.ErrorIs(t, err, kberrors.ErrFrontmatter)
}

func TestStemAndSynonymsWithoutStopwordPollution(t *testing.T) {
	assert.Equal(t, parser.Stem("площадка"), parser.Stem("площадки"))
	assert.Equal(t, parser.Stem("площадка"), parser.Stem("площадке"))
	assert.Equal(t, parser.Stem("loader"), parser.Stem("loaders"))

	synonyms := [][]string{
		{"трека", "linear", "таск-трекер"},
		{"пустышка", "empty_cart", "no_items_tag"},
	}
	glossary := "- **тариф без лимита (pro)** — описание\n"

	concepts := parser.ExpandQueryTerms("пустышка в треке", synonyms, glossary)
	require.Len(t, concepts, 2)

	flat := make(map[string]bool)
	for _, g := range concepts {
		for _, tok := range g {
			flat[tok] = true
		}
	}
	assert.True(t, flat["linear"], "expected synonym expansion from 'треке' -> 'трек' -> 'linear'")
	assert.True(t, flat["no_items_tag"], "expected compound token no_items_tag preserved whole")
	assert.False(t, flat["no"], "compound identifier must not leak standalone stop-word 'no'")
	assert.False(t, flat["без"], "multi-word glossary phrase must not leak stop-word 'без'")
}
