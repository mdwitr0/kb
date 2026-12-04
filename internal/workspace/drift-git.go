package workspace

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type gitCommitTouch struct {
	sha     string
	short   string
	date    string
	subject string
	files   []string
}

func (c gitCommitTouch) touchesPath(relSlash string) bool {
	if relSlash == "" || relSlash == "." {
		return len(c.files) > 0
	}
	prefix := relSlash + "/"
	for _, f := range c.files {
		if f == relSlash || strings.HasPrefix(f, prefix) {
			return true
		}
	}
	return false
}

type repoGitState struct {
	gitRoot        string
	unborn         bool
	shallow        bool
	shallowCommits map[string]bool
	dirtyFiles     map[string]bool
}

func (e *driftEngine) getRepoState(ctx context.Context, gitRoot string) (*repoGitState, error) {
	if st, ok := e.repos[gitRoot]; ok {
		return st, nil
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	st := &repoGitState{
		gitRoot:        gitRoot,
		shallowCommits: make(map[string]bool),
		dirtyFiles:     make(map[string]bool),
	}
	statusOut, err := runGitCmd(ctx, gitRoot, "status", "--porcelain=v1", "-b", "-uall")
	if err != nil {
		return nil, err
	}
	for _, line := range strings.Split(statusOut, "\n") {
		if strings.HasPrefix(line, "## ") {
			hdr := strings.ToLower(line)
			if strings.Contains(hdr, "no commits yet") || strings.Contains(hdr, "initial commit") {
				st.unborn = true
			}
			continue
		}
		if len(line) < 4 {
			continue
		}
		p := strings.TrimSpace(line[3:])
		if idx := strings.Index(p, " -> "); idx >= 0 {
			p = strings.TrimSpace(p[idx+4:])
		}
		p = strings.Trim(p, "\"")
		st.dirtyFiles[filepath.ToSlash(p)] = true
	}
	if !st.unborn {
		if shallowPathOut, serr := runGitCmd(ctx, gitRoot, "rev-parse", "--git-path", "shallow"); serr == nil {
			sp := strings.TrimSpace(shallowPathOut)
			if sp != "" {
				if !filepath.IsAbs(sp) {
					sp = filepath.Join(gitRoot, sp)
				}
				if rawShallow, rerr := os.ReadFile(sp); rerr == nil {
					for _, ln := range strings.Split(string(rawShallow), "\n") {
						sha := strings.TrimSpace(ln)
						if sha != "" {
							st.shallow = true
							st.shallowCommits[sha] = true
						}
					}
				}
			}
		}
	}
	e.repos[gitRoot] = st
	return st, nil
}

func (e *driftEngine) commitObjectExists(ctx context.Context, gitRoot string, sha string) bool {
	key := gitRoot + "::" + sha
	if ok, cached := e.commitExists[key]; cached {
		return ok
	}
	_, err := runGitCmd(ctx, gitRoot, "cat-file", "-e", sha+"^{commit}")
	exists := err == nil
	e.commitExists[key] = exists
	return exists
}

func (e *driftEngine) lastCommitTouchingFile(ctx context.Context, gitRoot string, relSlash string) (gitCommitTouch, bool) {
	key := gitRoot + "::" + relSlash
	if c, cached := e.fileTipCache[key]; cached {
		return c, c.sha != ""
	}
	out, err := runGitCmd(ctx, gitRoot, "log", "-1", "--format=%H|%h|%cs|%s", "--", filepath.FromSlash(relSlash))
	if err != nil || strings.TrimSpace(out) == "" {
		e.fileTipCache[key] = gitCommitTouch{}
		return gitCommitTouch{}, false
	}
	parts := strings.SplitN(strings.TrimSpace(out), "|", 4)
	if len(parts) < 4 {
		return gitCommitTouch{}, false
	}
	tip := gitCommitTouch{sha: parts[0], short: parts[1], date: parts[2], subject: parts[3]}
	e.fileTipCache[key] = tip
	return tip, true
}

func (e *driftEngine) commitsInRange(ctx context.Context, gitRoot string, baseSHA string) ([]gitCommitTouch, error) {
	key := gitRoot + "::" + baseSHA
	if list, ok := e.rangeCache[key]; ok {
		return list, nil
	}
	// `-c` emits non-merge commits in baseSHA..HEAD plus any evil-merge commits that altered files relative to all parents,
	// without false-positive files when a feature branch merges main.
	out, err := runGitCmd(ctx, gitRoot, "log", "-c", baseSHA+"..HEAD", "--format=COMMIT:%H|%h|%cs|%s", "--name-only")
	if err != nil {
		return nil, err
	}
	commits := parseBatchedGitLog(out)
	e.rangeCache[key] = commits
	return commits, nil
}

func firstParentTouches(ctx context.Context, gitRoot string, relSlash string) ([]gitCommitTouch, error) {
	out, err := runGitCmd(ctx, gitRoot, "log", "-5", "-m", "--first-parent", "--format=COMMIT:%H|%h|%cs|%s", "--name-only", "--", filepath.FromSlash(relSlash))
	if err != nil {
		if isUnbornGitBranch(err) {
			return nil, nil
		}
		return nil, err
	}
	return parseBatchedGitLog(out), nil
}

func parseBatchedGitLog(raw string) []gitCommitTouch {
	var out []gitCommitTouch
	var cur *gitCommitTouch
	seenFile := make(map[string]bool)

	flush := func() {
		if cur != nil {
			out = append(out, *cur)
			cur = nil
		}
	}

	for _, line := range strings.Split(raw, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if strings.HasPrefix(trimmed, "COMMIT:") {
			header := strings.TrimPrefix(trimmed, "COMMIT:")
			parts := strings.SplitN(header, "|", 4)
			if len(parts) < 4 {
				continue
			}
			if cur != nil && cur.sha == parts[0] {
				continue
			}
			flush()
			seenFile = make(map[string]bool)
			cur = &gitCommitTouch{
				sha:     parts[0],
				short:   parts[1],
				date:    parts[2],
				subject: parts[3],
			}
			continue
		}
		if cur != nil {
			f := filepath.ToSlash(trimmed)
			if !seenFile[f] {
				seenFile[f] = true
				cur.files = append(cur.files, f)
			}
		}
	}
	flush()
	return out
}

func formatCommitLines(commits []gitCommitTouch) []string {
	limit := len(commits)
	if limit > maxDriftCommitList {
		limit = maxDriftCommitList
	}
	lines := make([]string, 0, limit)
	for _, c := range commits[:limit] {
		lines = append(lines, fmt.Sprintf("%s %s %s", c.date, c.short, c.subject))
	}
	return lines
}

func shortSHA(sha string) string {
	if len(sha) > 10 {
		return sha[:10]
	}
	return sha
}

func runGitCmd(ctx context.Context, gitRoot string, args ...string) (string, error) {
	cmdCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	gitArgs := append([]string{"-C", gitRoot, "-c", "core.quotePath=false"}, args...)
	cmd := exec.CommandContext(cmdCtx, "git", gitArgs...)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return string(out), nil
}

func isUnbornGitBranch(err error) bool {
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		msg := strings.ToLower(string(exitErr.Stderr))
		return strings.Contains(msg, "does not have any commits yet") || strings.Contains(msg, "your current branch")
	}
	return false
}

func findNearestGitRoot(startDir string) string {
	cur := startDir
	for {
		if _, err := os.Stat(filepath.Join(cur, ".git")); err == nil {
			return cur
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return ""
		}
		cur = parent
	}
}
