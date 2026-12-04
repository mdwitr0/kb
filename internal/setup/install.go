package setup

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/mdwitr0/kb/internal/enum"
	kberrors "github.com/mdwitr0/kb/internal/errors"
	"github.com/mdwitr0/kb/internal/i18n"
)

const (
	codexBlockStart = "<!-- kb-rule:start -->"
	codexBlockEnd   = "<!-- kb-rule:end -->"
)

type Options struct {
	HomeDir       string
	BinDir        string
	SourceBinPath string
	InstallBinary bool
	Language      enum.Lang
	Agents        []enum.AgentTarget
	PathEnv       string
}

type Result struct {
	BinaryPath     string
	InstalledFiles []string
	BinInPath      bool
}

func DetectAgents(homeDir string) []enum.AgentTarget {
	var detected []enum.AgentTarget
	if dirExists(filepath.Join(homeDir, ".claude")) {
		detected = append(detected, enum.AgentClaude)
	}
	if dirExists(filepath.Join(homeDir, ".codex")) {
		detected = append(detected, enum.AgentCodex)
	}
	if dirExists(filepath.Join(homeDir, ".config", "opencode")) || dirExists(filepath.Join(homeDir, ".opencode")) {
		detected = append(detected, enum.AgentOpenCode)
	}
	if dirExists(filepath.Join(homeDir, ".pi")) {
		detected = append(detected, enum.AgentPi)
	}
	if dirExists(filepath.Join(homeDir, ".gemini")) {
		detected = append(detected, enum.AgentAGY)
	}
	if len(detected) == 0 {
		detected = []enum.AgentTarget{enum.AgentClaude, enum.AgentGeneric}
	}
	return detected
}

func Install(opts Options) (Result, error) {
	home := strings.TrimSpace(opts.HomeDir)
	if home == "" {
		return Result{}, kberrors.ErrInvalidArguments
	}
	lang := opts.Language
	if !lang.Valid() {
		lang = enum.LangEN
	}

	skillBody, err := i18n.SkillMarkdown(lang)
	if err != nil {
		return Result{}, err
	}
	ruleBody, err := i18n.RuleMarkdown(lang)
	if err != nil {
		return Result{}, err
	}
	onboardCmdBody, err := i18n.OnboardCommandMarkdown(lang)
	if err != nil {
		return Result{}, err
	}
	grillCmdBody, err := i18n.GrillCommandMarkdown(lang)
	if err != nil {
		return Result{}, err
	}

	var res Result
	seenFiles := make(map[string]bool)
	recordFile := func(p string) {
		if !seenFiles[p] {
			seenFiles[p] = true
			res.InstalledFiles = append(res.InstalledFiles, p)
		}
	}

	if opts.InstallBinary && strings.TrimSpace(opts.BinDir) != "" && strings.TrimSpace(opts.SourceBinPath) != "" {
		destBin := filepath.Join(opts.BinDir, "kb")
		if err := copyBinaryAtomic(opts.SourceBinPath, destBin); err != nil {
			return Result{}, err
		}
		res.BinaryPath = destBin
		res.BinInPath = isDirInPath(opts.BinDir, opts.PathEnv)
	} else if strings.TrimSpace(opts.BinDir) != "" {
		res.BinInPath = isDirInPath(opts.BinDir, opts.PathEnv)
	}

	for _, target := range opts.Agents {
		switch target {
		case enum.AgentClaude:
			skillPath := filepath.Join(home, ".claude", "skills", "kb", "SKILL.md")
			if err := writeTextAtomic(skillPath, skillBody, 0o644); err != nil {
				return Result{}, err
			}
			recordFile(skillPath)

			rulePath := filepath.Join(home, ".claude", "rules", "kb.md")
			if err := writeTextAtomic(rulePath, ruleBody, 0o644); err != nil {
				return Result{}, err
			}
			recordFile(rulePath)

			cmdPath := filepath.Join(home, ".claude", "commands", "kb-onboard.md")
			if err := writeTextAtomic(cmdPath, onboardCmdBody, 0o644); err != nil {
				return Result{}, err
			}
			recordFile(cmdPath)

			grillPath := filepath.Join(home, ".claude", "commands", "kb-grill.md")
			if err := writeTextAtomic(grillPath, grillCmdBody, 0o644); err != nil {
				return Result{}, err
			}
			recordFile(grillPath)

		case enum.AgentCodex:
			skillPath := filepath.Join(home, ".codex", "skills", "kb", "SKILL.md")
			if err := writeTextAtomic(skillPath, skillBody, 0o644); err != nil {
				return Result{}, err
			}
			recordFile(skillPath)

			agentsPath := filepath.Join(home, ".codex", "AGENTS.md")
			if err := upsertMarkedRuleBlock(agentsPath, ruleBody); err != nil {
				return Result{}, err
			}
			recordFile(agentsPath)

		case enum.AgentOpenCode:
			ocDir := filepath.Join(home, ".config", "opencode")
			skillPath := filepath.Join(ocDir, "skills", "kb", "SKILL.md")
			if err := writeTextAtomic(skillPath, skillBody, 0o644); err != nil {
				return Result{}, err
			}
			recordFile(skillPath)

			cmdPath := filepath.Join(ocDir, "commands", "kb-onboard.md")
			if err := writeTextAtomic(cmdPath, onboardCmdBody, 0o644); err != nil {
				return Result{}, err
			}
			recordFile(cmdPath)

			grillPath := filepath.Join(ocDir, "commands", "kb-grill.md")
			if err := writeTextAtomic(grillPath, grillCmdBody, 0o644); err != nil {
				return Result{}, err
			}
			recordFile(grillPath)

			agentsPath := filepath.Join(ocDir, "AGENTS.md")
			if err := upsertMarkedRuleBlock(agentsPath, ruleBody); err != nil {
				return Result{}, err
			}
			recordFile(agentsPath)

		case enum.AgentPi:
			piDir := filepath.Join(home, ".pi", "agent")
			skillPath := filepath.Join(piDir, "skills", "kb", "SKILL.md")
			if err := writeTextAtomic(skillPath, skillBody, 0o644); err != nil {
				return Result{}, err
			}
			recordFile(skillPath)

			promptPath := filepath.Join(piDir, "prompts", "kb-onboard.md")
			if err := writeTextAtomic(promptPath, onboardCmdBody, 0o644); err != nil {
				return Result{}, err
			}
			recordFile(promptPath)

			grillPath := filepath.Join(piDir, "prompts", "kb-grill.md")
			if err := writeTextAtomic(grillPath, grillCmdBody, 0o644); err != nil {
				return Result{}, err
			}
			recordFile(grillPath)

			appendSysPath := filepath.Join(piDir, "APPEND_SYSTEM.md")
			if err := upsertMarkedRuleBlock(appendSysPath, ruleBody); err != nil {
				return Result{}, err
			}
			recordFile(appendSysPath)

		case enum.AgentAGY:
			skillPath := filepath.Join(home, ".agents", "skills", "kb", "SKILL.md")
			if err := writeTextAtomic(skillPath, skillBody, 0o644); err != nil {
				return Result{}, err
			}
			recordFile(skillPath)

			agyRule := "---\ntrigger: always_on\n---\n\n" + ruleBody
			rulePath := filepath.Join(home, ".gemini", "config", "rules", "kb.md")
			if err := writeTextAtomic(rulePath, agyRule, 0o644); err != nil {
				return Result{}, err
			}
			recordFile(rulePath)

		case enum.AgentGeneric:
			skillPath := filepath.Join(home, ".agents", "skills", "kb", "SKILL.md")
			if err := writeTextAtomic(skillPath, skillBody, 0o644); err != nil {
				return Result{}, err
			}
			recordFile(skillPath)

		default:
			return Result{}, fmt.Errorf("%w: unknown agent target %q", kberrors.ErrInvalidArguments, target)
		}
	}

	return res, nil
}

func upsertMarkedRuleBlock(targetPath string, ruleBody string) error {
	writeTarget := targetPath
	if lstat, err := os.Lstat(targetPath); err == nil && lstat.Mode()&os.ModeSymlink != 0 {
		if resolved, rerr := filepath.EvalSymlinks(targetPath); rerr == nil {
			writeTarget = resolved
		}
	}

	var existing string
	if raw, err := os.ReadFile(writeTarget); err == nil {
		existing = strings.ReplaceAll(string(raw), "\r\n", "\n")
	} else if !os.IsNotExist(err) {
		return err
	}

	var kept []string
	skip := false
	for _, line := range strings.Split(existing, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == codexBlockStart {
			skip = true
			continue
		}
		if trimmed == codexBlockEnd {
			skip = false
			continue
		}
		if !skip {
			kept = append(kept, line)
		}
	}

	prefix := strings.TrimRight(strings.Join(kept, "\n"), " \t\n")
	cleanRule := strings.TrimRight(ruleBody, "\n")
	block := fmt.Sprintf("%s\n%s\n%s\n", codexBlockStart, cleanRule, codexBlockEnd)

	var final string
	if prefix == "" {
		final = block
	} else {
		final = prefix + "\n\n" + block
	}
	return writeTextAtomic(writeTarget, final, 0o644)
}

func copyBinaryAtomic(srcPath string, destPath string) error {
	srcAbs, err := filepath.Abs(srcPath)
	if err != nil {
		return err
	}
	destAbs, err := filepath.Abs(destPath)
	if err != nil {
		return err
	}
	if srcAbs == destAbs {
		return nil
	}
	if srcReal, err1 := filepath.EvalSymlinks(srcAbs); err1 == nil {
		if destReal, err2 := filepath.EvalSymlinks(destAbs); err2 == nil && srcReal == destReal {
			return nil
		}
	}

	if err := os.MkdirAll(filepath.Dir(destAbs), 0o755); err != nil {
		return err
	}
	in, err := os.Open(srcAbs)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()

	tmp, err := os.CreateTemp(filepath.Dir(destAbs), ".kb-bin-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := io.Copy(tmp, in); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Chmod(0o755); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, destAbs); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

func writeTextAtomic(destPath string, body string, mode os.FileMode) error {
	dir := filepath.Dir(destPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".kb-file-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.WriteString(body); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, destPath); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

func dirExists(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}

func isDirInPath(dir string, pathEnv string) bool {
	cleanTarget := filepath.Clean(dir)
	for _, entry := range filepath.SplitList(pathEnv) {
		if filepath.Clean(entry) == cleanTarget {
			return true
		}
	}
	return false
}
