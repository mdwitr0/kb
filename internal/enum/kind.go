package enum

type Kind string

const (
	KindSpec      Kind = "spec"
	KindDecision  Kind = "decision"
	KindRunbook   Kind = "runbook"
	KindReference Kind = "reference"
)

func ParseKind(raw string) (Kind, bool) {
	switch Kind(raw) {
	case KindSpec, KindDecision, KindRunbook, KindReference:
		return Kind(raw), true
	default:
		return "", false
	}
}
