package enum

import "strings"

type OnboardMode string

const (
	OnboardDocs OnboardMode = "docs"
	OnboardDeep OnboardMode = "deep"
)

func ParseOnboardMode(raw string) (OnboardMode, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "docs", "fast", "light":
		return OnboardDocs, true
	case "deep", "full", "code":
		return OnboardDeep, true
	default:
		return "", false
	}
}
