package i18n

import (
	"embed"
	"fmt"

	"github.com/mdwitr0/kb/internal/enum"
)

//go:embed assets/*
var embeddedFS embed.FS

func normalizeLang(lang enum.Lang) enum.Lang {
	if lang == enum.LangRU {
		return enum.LangRU
	}
	return enum.LangEN
}

func SkillMarkdown(lang enum.Lang) (string, error) {
	p := fmt.Sprintf("assets/%s/SKILL.md", normalizeLang(lang))
	raw, err := embeddedFS.ReadFile(p)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func RuleMarkdown(lang enum.Lang) (string, error) {
	p := fmt.Sprintf("assets/%s/rule.md", normalizeLang(lang))
	raw, err := embeddedFS.ReadFile(p)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func OnboardCommandMarkdown(lang enum.Lang) (string, error) {
	p := fmt.Sprintf("assets/%s/command-onboard.md", normalizeLang(lang))
	raw, err := embeddedFS.ReadFile(p)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func GrillCommandMarkdown(lang enum.Lang) (string, error) {
	p := fmt.Sprintf("assets/%s/command-grill.md", normalizeLang(lang))
	raw, err := embeddedFS.ReadFile(p)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func GrillProtocolMarkdown(lang enum.Lang) (string, error) {
	p := fmt.Sprintf("assets/%s/grill-protocol.md", normalizeLang(lang))
	raw, err := embeddedFS.ReadFile(p)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}
