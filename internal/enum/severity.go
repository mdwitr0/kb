package enum

type Severity string

const (
	SeverityError   Severity = "error"
	SeveritySuspect Severity = "suspect"
	SeverityWarn    Severity = "warn"
)
