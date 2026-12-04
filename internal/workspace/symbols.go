package workspace

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const maxSymbolScanFiles = 10000

func checkAnchorSymbol(ctx context.Context, targetAbs string, isDir bool, symbol string) (bool, bool) {
	if !isDir {
		raw, err := os.ReadFile(targetAbs)
		if err != nil {
			return false, false
		}
		ext := strings.ToLower(filepath.Ext(targetAbs))
		return hasSymbolDeclaration(string(raw), ext, symbol), false
	}

	found := false
	scanned := 0
	limitHit := false
	_ = filepath.WalkDir(targetAbs, func(path string, d fs.DirEntry, err error) error {
		if found || ctx.Err() != nil {
			return fs.SkipAll
		}
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if p := d.Name(); skippedWalkDirs[p] || strings.HasPrefix(p, ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if isTestFileName(d.Name()) {
			return nil
		}
		info, statErr := d.Info()
		if statErr != nil || info.Size() > maxReadBytes {
			return nil
		}
		if scanned >= maxSymbolScanFiles {
			limitHit = true
			return fs.SkipAll
		}
		scanned++
		raw, rerr := os.ReadFile(path)
		if rerr != nil {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(d.Name()))
		if hasSymbolDeclaration(string(raw), ext, symbol) {
			found = true
			return fs.SkipAll
		}
		return nil
	})
	if found {
		return true, false
	}
	return false, limitHit
}

func isTestFileName(name string) bool {
	lower := strings.ToLower(name)
	return strings.HasSuffix(lower, "_test.go") ||
		strings.HasSuffix(lower, ".test.ts") ||
		strings.HasSuffix(lower, ".spec.ts") ||
		strings.HasSuffix(lower, ".test.tsx") ||
		strings.HasSuffix(lower, ".spec.tsx") ||
		strings.HasSuffix(lower, ".test.js") ||
		strings.HasSuffix(lower, ".spec.js") ||
		strings.HasSuffix(lower, "_test.py") ||
		(strings.HasPrefix(lower, "test_") && strings.HasSuffix(lower, ".py"))
}

func hasSymbolDeclaration(src string, ext string, symbol string) bool {
	if symbol == "" {
		return false
	}
	stripped := stripCommentsAndStrings(src, ext)
	if !containsRuneIdentifier(stripped, symbol) {
		return false
	}

	switch ext {
	case ".go":
		return hasGoDeclaration(stripped, symbol)
	case ".ts", ".tsx", ".js", ".jsx", ".py", ".rs", ".java", ".kt", ".cs", ".rb", ".php", ".proto", ".sql":
		return hasCodeKeywordDeclaration(stripped, symbol)
	default:
		return true
	}
}

func hasGoDeclaration(stripped string, symbol string) bool {
	q := regexp.QuoteMeta(symbol)
	declRe := regexp.MustCompile(`(?m)^\s*(?:func\s+(?:\([^)]*\)\s*)?` + q + `\s*(?:\[|\()|(?:type|const|var)\s+` + q + `(?:$|\s|=|\[|\())`)
	for _, match := range declRe.FindAllStringIndex(stripped, -1) {
		sub := stripped[match[0]:match[1]]
		idx := strings.LastIndex(sub, symbol)
		if idx >= 0 && hasRuneBoundariesAt(stripped, match[0]+idx, len(symbol)) {
			return true
		}
	}

	inParenDecl := false
	parenDepth := 0
	inIface := false
	braceDepth := 0

	for _, line := range strings.Split(stripped, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if !inParenDecl && (strings.HasPrefix(trimmed, "const (") || strings.HasPrefix(trimmed, "const(") ||
			strings.HasPrefix(trimmed, "var (") || strings.HasPrefix(trimmed, "var(") ||
			strings.HasPrefix(trimmed, "type (") || strings.HasPrefix(trimmed, "type(")) {
			inParenDecl = true
			parenDepth = strings.Count(trimmed, "(") - strings.Count(trimmed, ")")
			if parenDepth <= 0 {
				inParenDecl = false
			}
			continue
		}
		if inParenDecl {
			if lineStartsWithIdent(trimmed, symbol) {
				return true
			}
			parenDepth += strings.Count(trimmed, "(") - strings.Count(trimmed, ")")
			if parenDepth <= 0 {
				inParenDecl = false
			}
			continue
		}

		if !inIface && strings.HasPrefix(trimmed, "type ") && strings.Contains(trimmed, "interface") && strings.Contains(trimmed, "{") {
			inIface = true
			braceDepth = strings.Count(trimmed, "{") - strings.Count(trimmed, "}")
			if braceDepth <= 0 {
				inIface = false
			}
			continue
		}
		if inIface {
			if lineStartsWithIdent(trimmed, symbol) {
				rest := strings.TrimSpace(trimmed[len(symbol):])
				if strings.HasPrefix(rest, "(") || strings.HasPrefix(rest, "[") {
					return true
				}
			}
			braceDepth += strings.Count(trimmed, "{") - strings.Count(trimmed, "}")
			if braceDepth <= 0 {
				inIface = false
			}
		}
	}
	return false
}

func hasCodeKeywordDeclaration(stripped string, symbol string) bool {
	q := regexp.QuoteMeta(symbol)
	kwPattern := `(?m)(?:` +
		`\b(?:function|class|interface|type|enum|namespace|const|let|var|def|fn|struct|trait|static|mod|macro_rules!|fun|val|record|message|service|rpc)\s+(?:mut\s+)?` + q +
		`|(?i:\b(?:table|view|function|procedure|trigger)\s+(?:if\s+not\s+exists\s+)?)` + q +
		`|^\s*(?:(?:public|private|protected|internal|static|async|override|virtual|abstract|readonly|export|default)\s+)+` + q + `\s*(?:\(|<|:|\=)` +
		`|^\s+` + q + `\s*(?:<[^>\n]+>)?\s*\([^;\n]*\)\s*(?::\s*[^=\{;\n]+)?\{` +
		`)`
	re := regexp.MustCompile(kwPattern)
	for _, match := range re.FindAllStringIndex(stripped, -1) {
		sub := stripped[match[0]:match[1]]
		idx := strings.LastIndex(sub, symbol)
		if idx < 0 {
			continue
		}
		absPos := match[0] + idx
		if hasRuneBoundariesAt(stripped, absPos, len(symbol)) {
			return true
		}
	}
	return false
}

func lineStartsWithIdent(trimmedLine string, symbol string) bool {
	if !strings.HasPrefix(trimmedLine, symbol) {
		return false
	}
	if len(trimmedLine) == len(symbol) {
		return true
	}
	r, _ := utf8.DecodeRuneInString(trimmedLine[len(symbol):])
	return !isIdentRune(r)
}

func containsRuneIdentifier(content string, symbol string) bool {
	offset := 0
	for {
		idx := strings.Index(content[offset:], symbol)
		if idx < 0 {
			return false
		}
		pos := offset + idx
		if hasRuneBoundariesAt(content, pos, len(symbol)) {
			return true
		}
		offset = pos + 1
	}
}

func hasRuneBoundariesAt(content string, pos int, symByteLen int) bool {
	end := pos + symByteLen
	leftOK := true
	if pos > 0 {
		prevRune, _ := utf8.DecodeLastRuneInString(content[:pos])
		leftOK = !isIdentRune(prevRune)
	}
	rightOK := true
	if end < len(content) {
		nextRune, _ := utf8.DecodeRuneInString(content[end:])
		rightOK = !isIdentRune(nextRune)
	}
	return leftOK && rightOK
}

func isIdentRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_'
}
