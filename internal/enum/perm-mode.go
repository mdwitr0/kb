package enum

import "strings"

type PermMode string

const (
	PermScoped PermMode = "scoped"
	PermYolo   PermMode = "yolo"
	PermPrompt PermMode = "prompt"
)

func ParsePermMode(raw string) (PermMode, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "scoped", "safe", "auto":
		return PermScoped, true
	case "yolo", "full", "bypass":
		return PermYolo, true
	case "prompt", "manual", "ask":
		return PermPrompt, true
	default:
		return "", false
	}
}
