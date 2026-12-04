package errors

import "errors"

var (
	ErrConfigNotFound   = errors.New("kb config (kb.yaml) not found in current or parent directories")
	ErrInvalidConfig    = errors.New("invalid kb configuration")
	ErrFrontmatter      = errors.New("invalid markdown frontmatter")
	ErrDomainNotFound   = errors.New("domain is not registered in kb.yaml")
	ErrChangeExists     = errors.New("change directory already exists")
	ErrChangeNotFound   = errors.New("change directory not found")
	ErrDeltaIncomplete  = errors.New("delta file has no non-empty ADDED, MODIFIED, or REMOVED items")
	ErrSpecNotUpdated   = errors.New("target domain spec verified_at was not updated for sync")
	ErrInvalidArguments = errors.New("invalid command arguments")
	ErrCanceled         = errors.New("setup canceled by user")
)
