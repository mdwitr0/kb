package parser

import (
	"regexp"
	"strings"
	"unicode"
)

var russianSuffixes = []string{
	"ами", "ями", "ого", "его", "ому", "ему", "ыми", "ими", "ать", "ять", "ить",
	"ах", "ях", "ов", "ев", "ей", "ой", "ий", "ый", "ая", "яя", "ое", "ее",
	"ам", "ям", "ом", "ем", "ью", "ия", "ие", "ии",
	"а", "я", "о", "е", "ы", "и", "у", "ю", "ь",
}

var englishSuffixes = []string{
	"ing", "ers", "ies", "ed", "es", "er", "s",
}

var glossaryLineRe = regexp.MustCompile(`^\s*-\s*\*\*([^*]+)\*\*\s*[—–-]\s*(.+)$`)

func Tokenize(input string) []string {
	lower := strings.ToLower(strings.ReplaceAll(input, "ё", "е"))
	var tokens []string
	seen := make(map[string]struct{})

	add := func(tok string) {
		if len([]rune(tok)) < 2 {
			return
		}
		if _, ok := seen[tok]; ok {
			return
		}
		seen[tok] = struct{}{}
		tokens = append(tokens, tok)
	}

	var cur []rune
	flushCompound := func() {
		if len(cur) == 0 {
			return
		}
		word := strings.Trim(string(cur), "-_.")
		cur = cur[:0]
		if word == "" {
			return
		}
		add(word)
		add(Stem(word))
		if strings.ContainsAny(word, "-_.") {
			parts := strings.FieldsFunc(word, func(r rune) bool {
				return r == '-' || r == '_' || r == '.'
			})
			for _, p := range parts {
				add(p)
				add(Stem(p))
			}
		}
	}

	for _, r := range lower {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_' || r == '.' {
			cur = append(cur, r)
		} else {
			flushCompound()
		}
	}
	flushCompound()
	return tokens
}

func Stem(word string) string {
	runes := []rune(word)
	if len(runes) < 4 {
		return word
	}
	hasCyrillic := false
	hasLatin := false
	for _, r := range runes {
		if unicode.In(r, unicode.Cyrillic) {
			hasCyrillic = true
		} else if unicode.In(r, unicode.Latin) {
			hasLatin = true
		}
	}
	if hasCyrillic && !hasLatin {
		for _, suf := range russianSuffixes {
			sufRunes := []rune(suf)
			if len(runes)-len(sufRunes) >= 3 && strings.HasSuffix(word, suf) {
				return string(runes[:len(runes)-len(sufRunes)])
			}
		}
		return word
	}
	if hasLatin && !hasCyrillic && !strings.ContainsAny(word, "-_.") {
		for _, suf := range englishSuffixes {
			if len(word)-len(suf) >= 3 && strings.HasSuffix(word, suf) {
				if suf == "ies" {
					return word[:len(word)-3] + "y"
				}
				return word[:len(word)-len(suf)]
			}
		}
	}
	return word
}

func ExpandQueryTerms(query string, synonymGroups [][]string, glossaryRaw string) [][]string {
	rawWords := strings.FieldsFunc(strings.ToLower(strings.ReplaceAll(query, "ё", "е")), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '-' && r != '_' && r != '.'
	})
	if len(rawWords) == 0 {
		return nil
	}

	adj := make(map[string][]string)
	linkGroup := func(group []string) {
		var canonical []string
		seen := make(map[string]struct{})
		for _, phrase := range group {
			norm := strings.ToLower(strings.TrimSpace(strings.ReplaceAll(phrase, "ё", "е")))
			// Multi-word phrases with spaces cannot be safely split into single-word cliques
			// without polluting stop-words ("без", "no"); keep only single-token identifiers/words.
			if norm == "" || strings.ContainsAny(norm, " \t\n") {
				continue
			}
			norm = strings.Trim(norm, "-_.")
			if len([]rune(norm)) < 2 {
				continue
			}
			for _, candidate := range []string{norm, Stem(norm)} {
				if _, ok := seen[candidate]; !ok {
					seen[candidate] = struct{}{}
					canonical = append(canonical, candidate)
				}
			}
		}
		for _, a := range canonical {
			for _, b := range canonical {
				if a != b {
					adj[a] = append(adj[a], b)
				}
			}
		}
	}

	for _, g := range synonymGroups {
		linkGroup(g)
	}
	for _, g := range extractGlossaryAliases(glossaryRaw) {
		linkGroup(g)
	}

	var concepts [][]string
	seenConcept := make(map[string]struct{})
	for _, w := range rawWords {
		w = strings.Trim(w, "-_.")
		if len([]rune(w)) < 2 {
			continue
		}
		stem := Stem(w)
		if _, dup := seenConcept[stem]; dup {
			continue
		}
		seenConcept[stem] = struct{}{}

		set := map[string]struct{}{
			w:    {},
			stem: {},
		}
		for _, syn := range adj[w] {
			set[syn] = struct{}{}
		}
		for _, syn := range adj[stem] {
			set[syn] = struct{}{}
		}
		group := make([]string, 0, len(set))
		for k := range set {
			group = append(group, k)
		}
		concepts = append(concepts, group)
	}
	return concepts
}

func extractGlossaryAliases(raw string) [][]string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var groups [][]string
	for _, line := range strings.Split(raw, "\n") {
		m := glossaryLineRe.FindStringSubmatch(line)
		if len(m) != 3 {
			continue
		}
		term := strings.TrimSpace(m[1])
		if strings.Contains(term, "(") && strings.Contains(term, ")") {
			openIdx := strings.Index(term, "(")
			closeIdx := strings.LastIndex(term, ")")
			if closeIdx > openIdx+1 {
				mainTerm := strings.TrimSpace(term[:openIdx])
				inside := strings.TrimSpace(term[openIdx+1 : closeIdx])
				if mainTerm != "" && inside != "" {
					groups = append(groups, []string{mainTerm, inside})
				}
			}
		}
	}
	return groups
}
