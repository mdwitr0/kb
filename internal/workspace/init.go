package workspace

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/mdwitr0/kb/internal/config"
	"github.com/mdwitr0/kb/internal/enum"
	kberrors "github.com/mdwitr0/kb/internal/errors"
	"github.com/mdwitr0/kb/internal/i18n"
)

type InitOptions struct {
	ProjectName string
	Language    enum.Lang
	SyncMirrors bool
	InstallHook bool
	Now         time.Time
}

type InitResult struct {
	ConfigCreated    bool
	Language         enum.Lang
	IndexPath        string
	BackupDir        string
	HookInstalled    bool
	SubprojectsCount int
}

func Init(rootDir string, opts InitOptions) (InitResult, error) {
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	absRoot, err := filepath.Abs(rootDir)
	if err != nil {
		return InitResult{}, err
	}
	rootDir = absRoot
	if err := os.MkdirAll(rootDir, 0o755); err != nil {
		return InitResult{}, err
	}
	var res InitResult

	var cfg config.Config
	cfgPath := filepath.Join(rootDir, config.FileName)
	if _, err := os.Stat(cfgPath); err == nil {
		loaded, lerr := config.Load(rootDir)
		if lerr != nil {
			return InitResult{}, lerr
		}
		if opts.Language.Valid() && opts.Language != loaded.Language {
			loaded.Language = opts.Language
			if serr := config.Save(rootDir, loaded); serr != nil {
				return InitResult{}, serr
			}
		}
		cfg = loaded
	} else {
		parentDir := filepath.Dir(rootDir)
		if parentDir != rootDir {
			if parentRoot, pErr := config.FindRoot(parentDir); pErr == nil {
				return InitResult{}, fmt.Errorf("%w: ancestor workspace %s already has %s; aggregate subproject knowledge into root kb/", kberrors.ErrInvalidConfig, parentRoot, config.FileName)
			}
		}
		projName := strings.TrimSpace(opts.ProjectName)
		if projName == "" {
			projName = filepath.Base(rootDir)
		}
		lang := opts.Language
		if !lang.Valid() {
			lang = enum.LangEN
		}
		cfg = config.DefaultForLang(projName, lang)
		if err := config.Save(rootDir, cfg); err != nil {
			return InitResult{}, err
		}
		res.ConfigCreated = true
	}

	dirs := []string{
		filepath.Join(rootDir, cfg.KBDir, "specs"),
		filepath.Join(rootDir, cfg.KBDir, "decisions"),
		filepath.Join(rootDir, cfg.KBDir, "runbooks"),
		filepath.Join(rootDir, cfg.ChangesDir),
		filepath.Join(rootDir, cfg.ArchiveDir, "reports"),
		filepath.Join(rootDir, cfg.ArchiveDir, "features"),
	}
	for _, d := range dirs {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return InitResult{}, err
		}
	}

	lbl := i18n.For(cfg.Language)

	inboxAbs := filepath.Join(rootDir, cfg.KBDir, InboxFileName)
	if _, err := os.Stat(inboxAbs); os.IsNotExist(err) {
		if err := os.WriteFile(inboxAbs, []byte(lbl.InitialInbox), 0o644); err != nil {
			return InitResult{}, err
		}
	}

	specsDir := filepath.Join(rootDir, cfg.KBDir, "specs")
	entries, err := os.ReadDir(specsDir)
	if err != nil {
		return InitResult{}, err
	}
	if len(entries) == 0 && len(cfg.Domains) > 0 {
		firstDom := cfg.Domains[0]
		seedSpec := filepath.Join(specsDir, firstDom.ID+".md")
		seedBody := fmt.Sprintf(`---
title: %q
domain: %q
kind: spec
status: active
triggers: [%s]
anchors: [%q]
verified_at: %s
---

# %s

%s
`, firstDom.Title, firstDom.ID, quoteTriggers(firstDom.Triggers), config.FileName, now.Format(time.DateOnly), firstDom.Title, lbl.SeedSpecBody)
		if err := os.WriteFile(seedSpec, []byte(seedBody), 0o644); err != nil {
			return InitResult{}, err
		}
	}

	if err := ensureRgIgnore(rootDir, cfg.ArchiveDir); err != nil {
		return InitResult{}, err
	}

	if opts.SyncMirrors {
		bk, err := syncRootMirrors(rootDir, cfg, now)
		if err != nil {
			return InitResult{}, err
		}
		res.BackupDir = bk
	}

	if opts.InstallHook {
		installed, err := installGitPreCommitHook(rootDir)
		if err != nil {
			return InitResult{}, err
		}
		res.HookInstalled = installed
	}

	docs, findings := ScanCanon(rootDir, cfg)
	for _, f := range findings {
		if f.Severity == enum.SeverityError {
			return InitResult{}, fmt.Errorf("%s", f.Format())
		}
	}
	indexPath, err := WriteIndex(rootDir, cfg, docs)
	if err != nil {
		return InitResult{}, err
	}
	res.Language = cfg.Language
	res.IndexPath = indexPath
	subs, _ := DiscoverSubprojects(context.Background(), rootDir, cfg, docs)
	res.SubprojectsCount = len(subs)
	return res, nil
}

func ensureRgIgnore(rootDir string, archiveDir string) error {
	rgPath := filepath.Join(rootDir, ".rgignore")
	rule := strings.Trim(filepath.ToSlash(archiveDir), "/") + "/"
	var existing string
	if raw, err := os.ReadFile(rgPath); err == nil {
		existing = string(raw)
		for _, line := range strings.Split(existing, "\n") {
			t := strings.TrimSpace(line)
			if t == rule || t == strings.TrimSuffix(rule, "/") {
				return nil
			}
		}
	}
	var b strings.Builder
	b.WriteString(existing)
	if existing != "" && !strings.HasSuffix(existing, "\n") {
		b.WriteByte('\n')
	}
	b.WriteString(rule + "\n")
	return os.WriteFile(rgPath, []byte(b.String()), 0o644)
}

func syncRootMirrors(rootDir string, cfg config.Config, now time.Time) (string, error) {
	master := strings.TrimSpace(cfg.RootInstruction.Master)
	if master == "" {
		return "", nil
	}
	masterAbs := filepath.Join(rootDir, filepath.FromSlash(master))
	if err := os.MkdirAll(filepath.Dir(masterAbs), 0o755); err != nil {
		return "", err
	}
	if lstat, err := os.Lstat(masterAbs); err == nil && lstat.Mode()&os.ModeSymlink != 0 {
		if _, statErr := os.Stat(masterAbs); statErr != nil {
			_ = os.Remove(masterAbs)
		}
	}
	if _, err := os.Stat(masterAbs); os.IsNotExist(err) {
		seeded := false
		for _, m := range cfg.RootInstruction.Mirrors {
			mAbs := filepath.Join(rootDir, filepath.FromSlash(m))
			if raw, rerr := os.ReadFile(mAbs); rerr == nil && len(raw) > 0 {
				if werr := os.WriteFile(masterAbs, raw, 0o644); werr != nil {
					return "", werr
				}
				seeded = true
				break
			}
		}
		if !seeded {
			stub := i18n.MasterDocStub(cfg.Language, cfg.Project, cfg.KBDir, IndexFileName)
			if err := os.WriteFile(masterAbs, []byte(stub), 0o644); err != nil {
				return "", err
			}
		}
	}

	masterBytes, err := os.ReadFile(masterAbs)
	if err != nil {
		return "", err
	}
	masterResolved, err := filepath.EvalSymlinks(masterAbs)
	if err != nil {
		return "", err
	}

	var backupDir string
	for _, mirror := range cfg.RootInstruction.Mirrors {
		mirror = strings.TrimSpace(mirror)
		if mirror == "" || mirror == master {
			continue
		}
		mirrorAbs := filepath.Join(rootDir, filepath.FromSlash(mirror))
		if err := os.MkdirAll(filepath.Dir(mirrorAbs), 0o755); err != nil {
			return "", err
		}
		lstat, lerr := os.Lstat(mirrorAbs)
		if lerr == nil {
			if lstat.Mode()&os.ModeSymlink != 0 {
				resolved, rerr := filepath.EvalSymlinks(mirrorAbs)
				if rerr == nil && resolved == masterResolved {
					continue
				}
			} else {
				mBytes, rerr := os.ReadFile(mirrorAbs)
				if rerr == nil && !bytes.Equal(mBytes, masterBytes) {
					if backupDir == "" {
						backupDir = filepath.Join(rootDir, cfg.ArchiveDir, fmt.Sprintf("kb-backup-%d", now.Unix()))
					}
					bkFile := filepath.Join(backupDir, filepath.FromSlash(mirror))
					if err := os.MkdirAll(filepath.Dir(bkFile), 0o755); err != nil {
						return "", err
					}
					if err := os.WriteFile(bkFile, mBytes, 0o644); err != nil {
						return "", err
					}
				}
			}
			if err := os.Remove(mirrorAbs); err != nil {
				return "", err
			}
		}
		relTarget, rerr := filepath.Rel(filepath.Dir(mirrorAbs), masterAbs)
		if rerr != nil {
			relTarget = master
		}
		if err := os.Symlink(relTarget, mirrorAbs); err != nil {
			return "", err
		}
	}
	return backupDir, nil
}

func installGitPreCommitHook(rootDir string) (bool, error) {
	if _, err := os.Stat(filepath.Join(rootDir, ".git")); err != nil {
		return false, nil
	}
	out, err := exec.Command("git", "-C", rootDir, "rev-parse", "--git-path", "hooks").Output()
	var hooksDir string
	if err == nil && strings.TrimSpace(string(out)) != "" {
		hooksDir = strings.TrimSpace(string(out))
		if !filepath.IsAbs(hooksDir) {
			hooksDir = filepath.Join(rootDir, hooksDir)
		}
	} else {
		gitEntry := filepath.Join(rootDir, ".git")
		info, statErr := os.Stat(gitEntry)
		if statErr != nil || !info.IsDir() {
			return false, nil
		}
		hooksDir = filepath.Join(gitEntry, "hooks")
	}

	if err := os.MkdirAll(hooksDir, 0o755); err != nil {
		return false, err
	}
	hookPath := filepath.Join(hooksDir, "pre-commit")
	const marker = "# kb-pre-commit-gate"
	snippet := fmt.Sprintf("\n%s\nif command -v kb >/dev/null 2>&1 && [ -f kb.yaml ]; then\n  kb check --quiet || exit 1\nfi\n", marker)

	if raw, rerr := os.ReadFile(hookPath); rerr == nil {
		if strings.Contains(string(raw), marker) {
			return true, nil
		}
		updated := string(raw) + snippet
		if err := os.WriteFile(hookPath, []byte(updated), 0o755); err != nil {
			return false, err
		}
		return true, nil
	}
	content := "#!/usr/bin/env bash\nset -e\n" + snippet
	if err := os.WriteFile(hookPath, []byte(content), 0o755); err != nil {
		return false, err
	}
	return true, nil
}

func quoteTriggers(in []string) string {
	if len(in) == 0 {
		return ""
	}
	quoted := make([]string, 0, len(in))
	for _, s := range in {
		quoted = append(quoted, fmt.Sprintf("%q", s))
	}
	return strings.Join(quoted, ", ")
}
