package enum

import "strings"

type AgentTarget string

const (
	AgentClaude   AgentTarget = "claude"
	AgentCodex    AgentTarget = "codex"
	AgentOpenCode AgentTarget = "opencode"
	AgentPi       AgentTarget = "pi"
	AgentAGY      AgentTarget = "agy"
	AgentGeneric  AgentTarget = "generic"
)

func AllAgentTargets() []AgentTarget {
	return []AgentTarget{
		AgentClaude,
		AgentCodex,
		AgentOpenCode,
		AgentPi,
		AgentAGY,
		AgentGeneric,
	}
}

func ParseAgentTarget(raw string) (AgentTarget, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "claude", "claude-code":
		return AgentClaude, true
	case "codex", "openai-codex":
		return AgentCodex, true
	case "opencode", "open-code":
		return AgentOpenCode, true
	case "pi", "pi-coding-agent":
		return AgentPi, true
	case "agy", "antigravity", "gemini":
		return AgentAGY, true
	case "generic", "agents":
		return AgentGeneric, true
	default:
		return "", false
	}
}
