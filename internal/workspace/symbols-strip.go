package workspace

import "strings"

var cStyleExts = map[string]bool{
	".go": true, ".ts": true, ".tsx": true, ".js": true, ".jsx": true,
	".rs": true, ".java": true, ".kt": true, ".cs": true, ".swift": true,
	".c": true, ".cpp": true, ".h": true, ".hpp": true, ".proto": true, ".php": true,
}

var hashStyleExts = map[string]bool{
	".py": true, ".rb": true, ".sh": true, ".bash": true, ".zsh": true,
	".yaml": true, ".yml": true, ".toml": true,
}

func stripCommentsAndStrings(src string, ext string) string {
	if cStyleExts[ext] {
		return stripCStyle(src, ext == ".rs")
	}
	if hashStyleExts[ext] {
		return stripHashStyle(src, ext == ".py")
	}
	if ext == ".sql" {
		return stripSQLStyle(src)
	}
	return src
}

func stripCStyle(src string, rustLifetimes bool) string {
	var b strings.Builder
	b.Grow(len(src))
	n := len(src)
	for i := 0; i < n; {
		if i+1 < n && src[i] == '/' && src[i+1] == '/' {
			for i < n && src[i] != '\n' {
				b.WriteByte(' ')
				i++
			}
			continue
		}
		if i+1 < n && src[i] == '/' && src[i+1] == '*' {
			b.WriteString("  ")
			i += 2
			for i < n {
				if i+1 < n && src[i] == '*' && src[i+1] == '/' {
					b.WriteString("  ")
					i += 2
					break
				}
				if src[i] == '\n' {
					b.WriteByte('\n')
				} else {
					b.WriteByte(' ')
				}
				i++
			}
			continue
		}
		if src[i] == '\'' && rustLifetimes && !isRustCharLiteralAt(src, i) {
			b.WriteByte('\'')
			i++
			continue
		}
		if src[i] == '"' || src[i] == '\'' {
			quote := src[i]
			b.WriteByte(quote)
			i++
			for i < n && src[i] != quote {
				if src[i] == '\\' && i+1 < n {
					b.WriteString("  ")
					i += 2
					continue
				}
				if src[i] == '\n' {
					b.WriteByte('\n')
				} else {
					b.WriteByte(' ')
				}
				i++
			}
			if i < n {
				b.WriteByte(quote)
				i++
			}
			continue
		}
		if src[i] == '`' {
			b.WriteByte('`')
			i++
			for i < n && src[i] != '`' {
				if src[i] == '\n' {
					b.WriteByte('\n')
				} else {
					b.WriteByte(' ')
				}
				i++
			}
			if i < n {
				b.WriteByte('`')
				i++
			}
			continue
		}
		b.WriteByte(src[i])
		i++
	}
	return b.String()
}

func isRustCharLiteralAt(src string, start int) bool {
	limit := start + 14
	if limit > len(src) {
		limit = len(src)
	}
	for j := start + 1; j < limit; j++ {
		if src[j] == '\\' && j+1 < limit {
			j++
			continue
		}
		if src[j] == '\n' || src[j] == '\r' {
			return false
		}
		if src[j] == '\'' {
			return j > start+1
		}
	}
	return false
}

func stripHashStyle(src string, tripleQuotes bool) string {
	var b strings.Builder
	b.Grow(len(src))
	n := len(src)
	for i := 0; i < n; {
		if tripleQuotes && i+2 < n && ((src[i] == '"' && src[i+1] == '"' && src[i+2] == '"') || (src[i] == '\'' && src[i+1] == '\'' && src[i+2] == '\'')) {
			delim := src[i : i+3]
			b.WriteString("   ")
			i += 3
			for i < n {
				if i+2 < n && src[i:i+3] == delim {
					b.WriteString("   ")
					i += 3
					break
				}
				if src[i] == '\n' {
					b.WriteByte('\n')
				} else {
					b.WriteByte(' ')
				}
				i++
			}
			continue
		}
		if src[i] == '#' {
			for i < n && src[i] != '\n' {
				b.WriteByte(' ')
				i++
			}
			continue
		}
		if src[i] == '"' || src[i] == '\'' {
			quote := src[i]
			b.WriteByte(quote)
			i++
			for i < n && src[i] != quote && src[i] != '\n' {
				if src[i] == '\\' && i+1 < n {
					b.WriteString("  ")
					i += 2
					continue
				}
				b.WriteByte(' ')
				i++
			}
			if i < n && src[i] == quote {
				b.WriteByte(quote)
				i++
			}
			continue
		}
		b.WriteByte(src[i])
		i++
	}
	return b.String()
}

func stripSQLStyle(src string) string {
	var b strings.Builder
	b.Grow(len(src))
	n := len(src)
	for i := 0; i < n; {
		if i+1 < n && src[i] == '-' && src[i+1] == '-' {
			for i < n && src[i] != '\n' {
				b.WriteByte(' ')
				i++
			}
			continue
		}
		if i+1 < n && src[i] == '/' && src[i+1] == '*' {
			b.WriteString("  ")
			i += 2
			for i < n {
				if i+1 < n && src[i] == '*' && src[i+1] == '/' {
					b.WriteString("  ")
					i += 2
					break
				}
				if src[i] == '\n' {
					b.WriteByte('\n')
				} else {
					b.WriteByte(' ')
				}
				i++
			}
			continue
		}
		if src[i] == '\'' {
			b.WriteByte('\'')
			i++
			for i < n && src[i] != '\'' {
				if src[i] == '\n' {
					b.WriteByte('\n')
				} else {
					b.WriteByte(' ')
				}
				i++
			}
			if i < n {
				b.WriteByte('\'')
				i++
			}
			continue
		}
		b.WriteByte(src[i])
		i++
	}
	return b.String()
}
