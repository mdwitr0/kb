package enum

type Status string

const (
	StatusActive     Status = "active"
	StatusSuperseded Status = "superseded"
	StatusDraft      Status = "draft"
)

func ParseStatus(raw string) (Status, bool) {
	switch Status(raw) {
	case StatusActive, StatusSuperseded, StatusDraft:
		return Status(raw), true
	default:
		return "", false
	}
}
