package enum

import "strings"

type Lang string

const (
	LangEN Lang = "en"
	LangRU Lang = "ru"
)

func ParseLang(raw string) (Lang, bool) {
	switch Lang(strings.ToLower(strings.TrimSpace(raw))) {
	case LangEN, "eng", "english":
		return LangEN, true
	case LangRU, "rus", "russian":
		return LangRU, true
	default:
		return "", false
	}
}

func (l Lang) Valid() bool {
	return l == LangEN || l == LangRU
}
