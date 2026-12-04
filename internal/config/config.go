package config

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/mdwitr0/kb/internal/enum"
	kberrors "github.com/mdwitr0/kb/internal/errors"
	"github.com/mdwitr0/kb/internal/i18n"
)

const FileName = "kb.yaml"

var domainIDRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

type RootInstruction struct {
	Master   string   `yaml:"master"`
	Mirrors  []string `yaml:"mirrors,omitempty"`
	MaxBytes int64    `yaml:"max_bytes"`
}

type Budgets struct {
	IndexMaxBytes int64 `yaml:"index_max_bytes"`
	DocMaxBytes   int64 `yaml:"doc_max_bytes"`
	InboxMaxLines int   `yaml:"inbox_max_lines"`
}

type ExtraCanon struct {
	Glob             string    `yaml:"glob"`
	Kind             enum.Kind `yaml:"kind"`
	DefaultDomain    string    `yaml:"default_domain,omitempty"`
	DomainFromParent bool      `yaml:"domain_from_parent,omitempty"`
	StripSuffix      string    `yaml:"strip_suffix,omitempty"`
}

type DomainConfig struct {
	ID       string   `yaml:"id"`
	Title    string   `yaml:"title"`
	Triggers []string `yaml:"triggers,omitempty"`
}

type Config struct {
	Project           string          `yaml:"project"`
	Language          enum.Lang       `yaml:"language,omitempty"`
	KBDir             string          `yaml:"kb_dir"`
	ArchiveDir        string          `yaml:"archive_dir"`
	ChangesDir        string          `yaml:"changes_dir"`
	GlossaryFile      string          `yaml:"glossary_file,omitempty"`
	RootInstruction   RootInstruction `yaml:"root_instruction"`
	Budgets           Budgets         `yaml:"budgets"`
	ExtraCanon        []ExtraCanon    `yaml:"extra_canon,omitempty"`
	ReportScanDirs    []string        `yaml:"report_scan_dirs,omitempty"`
	IgnoreGlobs       []string        `yaml:"ignore_globs,omitempty"`
	IgnoreSubprojects []string        `yaml:"ignore_subprojects,omitempty"`
	Synonyms          [][]string      `yaml:"synonyms,omitempty"`
	Domains           []DomainConfig  `yaml:"domains"`
}

func Default(projectName string) Config {
	return DefaultForLang(projectName, enum.LangEN)
}

func DefaultForLang(projectName string, lang enum.Lang) Config {
	name := strings.TrimSpace(projectName)
	if name == "" {
		name = "project"
	}
	if !lang.Valid() {
		lang = enum.LangEN
	}
	lbl := i18n.For(lang)
	return Config{
		Project:      name,
		Language:     lang,
		KBDir:        "kb",
		ArchiveDir:   "archive",
		ChangesDir:   "changes",
		GlossaryFile: "glossary.md",
		RootInstruction: RootInstruction{
			Master:   "CLAUDE.md",
			Mirrors:  []string{"AGENTS.md", "GEMINI.md"},
			MaxBytes: 20480,
		},
		Budgets: Budgets{
			IndexMaxBytes: 12288,
			DocMaxBytes:   24576,
			InboxMaxLines: 50,
		},
		ReportScanDirs: []string{".", "docs"},
		Domains: []DomainConfig{
			{
				ID:       "platform",
				Title:    lbl.DefaultDomainTitle,
				Triggers: lbl.DefaultDomainTriggers,
			},
		},
	}
}

func FindRoot(startDir string) (string, error) {
	abs, err := filepath.Abs(startDir)
	if err != nil {
		return "", errors.Join(kberrors.ErrConfigNotFound, err)
	}
	cur := abs
	for {
		candidate := filepath.Join(cur, FileName)
		info, statErr := os.Stat(candidate)
		if statErr == nil && !info.IsDir() {
			return cur, nil
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", kberrors.ErrConfigNotFound
		}
		cur = parent
	}
}

func Load(rootDir string) (Config, error) {
	path := filepath.Join(rootDir, FileName)
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return Config{}, errors.Join(kberrors.ErrConfigNotFound, err)
		}
		return Config{}, errors.Join(kberrors.ErrInvalidConfig, err)
	}
	var cfg Config
	dec := yaml.NewDecoder(strings.NewReader(string(raw)))
	dec.KnownFields(true)
	if err := dec.Decode(&cfg); err != nil {
		return Config{}, errors.Join(kberrors.ErrInvalidConfig, err)
	}
	cfg.applyDefaults()
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func Save(rootDir string, cfg Config) error {
	cfg.applyDefaults()
	if err := cfg.Validate(); err != nil {
		return err
	}
	raw, err := yaml.Marshal(&cfg)
	if err != nil {
		return errors.Join(kberrors.ErrInvalidConfig, err)
	}
	tmpFile, err := os.CreateTemp(rootDir, ".kb-config-*.tmp")
	if err != nil {
		return errors.Join(kberrors.ErrInvalidConfig, err)
	}
	tmpName := tmpFile.Name()
	if _, err := tmpFile.Write(raw); err != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmpName)
		return errors.Join(kberrors.ErrInvalidConfig, err)
	}
	if err := tmpFile.Chmod(0o644); err != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmpName)
		return errors.Join(kberrors.ErrInvalidConfig, err)
	}
	if err := tmpFile.Close(); err != nil {
		_ = os.Remove(tmpName)
		return errors.Join(kberrors.ErrInvalidConfig, err)
	}
	path := filepath.Join(rootDir, FileName)
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return errors.Join(kberrors.ErrInvalidConfig, err)
	}
	return nil
}

func (c *Config) applyDefaults() {
	if strings.TrimSpace(string(c.Language)) == "" {
		c.Language = enum.LangEN
	}
	if strings.TrimSpace(c.KBDir) == "" {
		c.KBDir = "kb"
	}
	if strings.TrimSpace(c.ArchiveDir) == "" {
		c.ArchiveDir = "archive"
	}
	if strings.TrimSpace(c.ChangesDir) == "" {
		c.ChangesDir = "changes"
	}
	if c.Budgets.IndexMaxBytes <= 0 {
		c.Budgets.IndexMaxBytes = 12288
	}
	if c.Budgets.DocMaxBytes <= 0 {
		c.Budgets.DocMaxBytes = 24576
	}
	if c.Budgets.InboxMaxLines <= 0 {
		c.Budgets.InboxMaxLines = 50
	}
	if c.RootInstruction.MaxBytes <= 0 {
		c.RootInstruction.MaxBytes = 20480
	}
}

func (c Config) Validate() error {
	if strings.TrimSpace(c.Project) == "" {
		return kberrors.ErrInvalidConfig
	}
	if !c.Language.Valid() {
		return kberrors.ErrInvalidConfig
	}
	if !isSafeRelPath(c.KBDir) || !isSafeRelPath(c.ArchiveDir) || !isSafeRelPath(c.ChangesDir) {
		return kberrors.ErrInvalidConfig
	}
	if c.GlossaryFile != "" && !isSafeRelPath(c.GlossaryFile) {
		return kberrors.ErrInvalidConfig
	}
	if c.RootInstruction.Master != "" && !isSafeRelPath(c.RootInstruction.Master) {
		return kberrors.ErrInvalidConfig
	}
	for _, m := range c.RootInstruction.Mirrors {
		if m != "" && !isSafeRelPath(m) {
			return kberrors.ErrInvalidConfig
		}
	}
	if len(c.Domains) == 0 {
		return kberrors.ErrInvalidConfig
	}
	seen := make(map[string]struct{}, len(c.Domains))
	for _, d := range c.Domains {
		id := strings.TrimSpace(d.ID)
		if !domainIDRe.MatchString(id) || strings.TrimSpace(d.Title) == "" {
			return kberrors.ErrInvalidConfig
		}
		if _, dup := seen[id]; dup {
			return kberrors.ErrInvalidConfig
		}
		seen[id] = struct{}{}
	}
	for _, ec := range c.ExtraCanon {
		glob := strings.TrimSpace(ec.Glob)
		if glob == "" || !isSafeRelPath(glob) || strings.Contains(glob, "**") {
			return kberrors.ErrInvalidConfig
		}
		if _, err := filepath.Match(filepath.FromSlash(glob), "probe"); err != nil {
			return errors.Join(kberrors.ErrInvalidConfig, err)
		}
		if _, ok := enum.ParseKind(string(ec.Kind)); !ok {
			return kberrors.ErrInvalidConfig
		}
	}
	for _, ig := range c.IgnoreGlobs {
		g := strings.TrimSuffix(filepath.ToSlash(strings.TrimSpace(ig)), "/**")
		if g == "" {
			continue
		}
		if _, err := filepath.Match(g, "probe"); err != nil {
			return errors.Join(kberrors.ErrInvalidConfig, err)
		}
	}
	for _, sp := range c.IgnoreSubprojects {
		g := strings.TrimSuffix(filepath.ToSlash(strings.TrimSpace(sp)), "/**")
		if g == "" {
			continue
		}
		if !isSafeRelPath(g) {
			return kberrors.ErrInvalidConfig
		}
		if _, err := filepath.Match(g, "probe"); err != nil {
			return errors.Join(kberrors.ErrInvalidConfig, err)
		}
	}
	return nil
}

func (c Config) HasDomain(id string) bool {
	for _, d := range c.Domains {
		if d.ID == id {
			return true
		}
	}
	return false
}

func (c Config) DomainByID(id string) (DomainConfig, bool) {
	for _, d := range c.Domains {
		if d.ID == id {
			return d, true
		}
	}
	return DomainConfig{}, false
}

func isSafeRelPath(p string) bool {
	trimmed := strings.TrimSpace(p)
	if trimmed == "" || filepath.IsAbs(trimmed) {
		return false
	}
	cleaned := filepath.ToSlash(filepath.Clean(trimmed))
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return false
	}
	return true
}
