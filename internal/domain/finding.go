package domain

import (
	"fmt"

	"github.com/mdwitr0/kb/internal/enum"
)

type Finding struct {
	Severity enum.Severity
	Code     string
	RelPath  string
	Anchor   string
	Message  string
	Commits  []string
}

func (f Finding) Format() string {
	if f.RelPath == "" {
		return fmt.Sprintf("[%s] %s: %s", f.Severity, f.Code, f.Message)
	}
	return fmt.Sprintf("[%s] %s (%s): %s", f.Severity, f.Code, f.RelPath, f.Message)
}
