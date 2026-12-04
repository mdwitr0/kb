package workspace

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mdwitr0/kb/internal/config"
	kberrors "github.com/mdwitr0/kb/internal/errors"
)

func AppendNote(rootDir string, cfg config.Config, domainID string, note string, now time.Time) (string, error) {
	cleaned := strings.Join(strings.Fields(strings.TrimSpace(note)), " ")
	if cleaned == "" {
		return "", kberrors.ErrInvalidArguments
	}
	dom := strings.TrimSpace(domainID)
	if dom != "" && !cfg.HasDomain(dom) {
		return "", kberrors.ErrDomainNotFound
	}
	if dom == "" {
		dom = "general"
	}

	kbAbs := filepath.Join(rootDir, cfg.KBDir)
	if err := os.MkdirAll(kbAbs, 0o755); err != nil {
		return "", err
	}
	inboxPath := filepath.Join(kbAbs, InboxFileName)

	f, err := os.OpenFile(inboxPath, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return "", err
	}
	defer func() {
		_ = f.Close()
	}()

	if err := lockFile(f); err != nil {
		return "", err
	}
	defer func() {
		_ = unlockFile(f)
	}()

	info, err := f.Stat()
	if err != nil {
		return "", err
	}

	var prefix string
	if info.Size() == 0 {
		prefix = "# Входящие наблюдения (inbox)\n\nСюда сбрасываются быстрые факты в ходе задач (`kb note`). Разбираются в `kb/specs/` или `kb/decisions/`.\n\n"
	} else {
		last := make([]byte, 1)
		if _, err := f.ReadAt(last, info.Size()-1); err == nil && last[0] != '\n' {
			prefix = "\n"
		}
	}

	if _, err := f.Seek(0, io.SeekEnd); err != nil {
		return "", err
	}

	stamp := now.Format(time.DateOnly + " 15:04")
	entry := fmt.Sprintf("%s- [%s] [%s] %s\n", prefix, stamp, dom, cleaned)
	if _, err := f.WriteString(entry); err != nil {
		return "", err
	}
	if err := f.Sync(); err != nil {
		return "", err
	}
	return inboxPath, nil
}
