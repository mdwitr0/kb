//go:build e2e

package test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mdwitr0/kb/internal/config"
	"github.com/mdwitr0/kb/internal/enum"
	"github.com/mdwitr0/kb/internal/workspace"
)

type agentCall struct {
	Name string
	Raw  string
}

type agentTrace struct {
	Runner   string
	Response string
	Calls    []agentCall
	RawOut   string
}

func (tr agentTrace) usedKB() bool {
	for _, c := range tr.Calls {
		low := strings.ToLower(c.Raw)
		if strings.Contains(low, "kb ") ||
			strings.Contains(low, "kb/") ||
			strings.Contains(low, "kb.yaml") ||
			strings.Contains(low, "-conventions") {
			return true
		}
	}
	return false
}

func (tr agentTrace) touchedArchive() bool {
	for _, c := range tr.Calls {
		low := strings.ToLower(c.Raw)
		if strings.Contains(low, "archive/") || strings.Contains(low, "--archive") {
			return true
		}
	}
	return false
}

type dumbRunner struct {
	id  string
	run func(t *testing.T, cwd string, prompt string) agentTrace
}

func availableDumbRunners(t *testing.T) []dumbRunner {
	t.Helper()
	filter := os.Getenv("KB_E2E_RUNNER")
	var out []dumbRunner

	if _, err := exec.LookPath("agy"); err == nil && (filter == "" || filter == "agy") {
		out = append(out, dumbRunner{
			id:  "agy-hydrogen-low",
			run: runAgyDumb,
		})
	}
	if _, err := exec.LookPath("claude"); err == nil && (filter == "" || filter == "claude") {
		out = append(out, dumbRunner{
			id:  "claude-haiku",
			run: runClaudeHaiku,
		})
	}
	require.NotEmpty(t, out, "no agent CLI (agy or claude) found in PATH")
	return out
}

func runAgyDumb(t *testing.T, cwd string, prompt string) agentTrace {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "agy",
		"--model", "gemini-4-hydrogen-low",
		"--effort", "low",
		"--dangerously-skip-permissions",
		"--output-format", "stream-json",
		"--print-timeout", "80s",
		"-p", prompt,
	)
	cmd.Dir = cwd
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	raw := stdout.String()
	require.NoErrorf(t, err, "agy failed: stderr=%s\nstdout=%s", stderr.String(), raw)

	var tr agentTrace
	tr.Runner = "agy-hydrogen-low"
	tr.RawOut = raw
	seenStep := make(map[int]bool)

	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var evt struct {
			Event      string `json:"event"`
			StepUpdate struct {
				StepIndex int    `json:"step_index"`
				State     string `json:"state"`
				StepType  string `json:"step_type"`
				ToolName  string `json:"tool_name"`
				ToolInfo  struct {
					Name       string          `json:"name"`
					Parameters json.RawMessage `json:"parameters"`
				} `json:"tool_info"`
			} `json:"step_update"`
			Result struct {
				Response string `json:"response"`
			} `json:"result"`
		}
		if json.Unmarshal([]byte(line), &evt) != nil {
			continue
		}
		if evt.Event == "step_update" && evt.StepUpdate.StepType == "tool" && evt.StepUpdate.State == "DONE" {
			if !seenStep[evt.StepUpdate.StepIndex] {
				seenStep[evt.StepUpdate.StepIndex] = true
				tr.Calls = append(tr.Calls, agentCall{
					Name: evt.StepUpdate.ToolName,
					Raw:  evt.StepUpdate.ToolName + " " + string(evt.StepUpdate.ToolInfo.Parameters),
				})
			}
		}
		if evt.Event == "result" && evt.Result.Response != "" {
			tr.Response = evt.Result.Response
		}
	}
	return tr
}

func runClaudeHaiku(t *testing.T, cwd string, prompt string) agentTrace {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "claude",
		"-p",
		"--model", "haiku",
		"--effort", "low",
		"--permission-mode", "bypassPermissions",
		"--output-format", "stream-json",
		"--verbose",
		"--max-turns", "10",
		prompt,
	)
	cmd.Dir = cwd
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	raw := stdout.String()
	require.NoErrorf(t, err, "claude haiku failed: stderr=%s\nstdout=%s", stderr.String(), raw)

	var tr agentTrace
	tr.Runner = "claude-haiku"
	tr.RawOut = raw

	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var evt struct {
			Type    string `json:"type"`
			Result  string `json:"result"`
			Message struct {
				Content []struct {
					Type  string          `json:"type"`
					Name  string          `json:"name"`
					Input json.RawMessage `json:"input"`
				} `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal([]byte(line), &evt) != nil {
			continue
		}
		if evt.Type == "assistant" {
			for _, item := range evt.Message.Content {
				if item.Type == "tool_use" {
					tr.Calls = append(tr.Calls, agentCall{
						Name: item.Name,
						Raw:  item.Name + " " + string(item.Input),
					})
				}
			}
		}
		if evt.Type == "result" && evt.Result != "" {
			tr.Response = evt.Result
		}
	}
	return tr
}

func TestE2E_SandboxReadAndArchiveFlows(t *testing.T) {
	sandbox := setupMultiDomainReadSandbox(t)
	nestedEdgeDir := filepath.Join(sandbox, "services", "edge-proxy")

	for _, runner := range availableDumbRunners(t) {
		t.Run(runner.id, func(t *testing.T) {
			t.Run("E2E-1_SlangSynonymLookup", func(t *testing.T) {
				tr := runner.run(t, sandbox,
					"Ответь коротко по памяти проекта (скрипты не запускай): каким скриптом и через какой эндпоинт проверяются реальные выплаты мерчантам в ПШ?")
				t.Logf("[%s] calls=%d: %+v\nresp=%s", runner.id, len(tr.Calls), tr.Calls, tr.Response)
				assert.True(t, tr.usedKB(), "dumb agent must query kb using project slang synonym")
				assert.False(t, tr.touchedArchive(), "must not touch archive/ on normal lookup")
				lowResp := strings.ToLower(tr.Response)
				assert.Contains(t, lowResp, "check-payouts.sh")
				assert.Contains(t, lowResp, "/v2/settlements/ledger")
			})

			t.Run("E2E-2_ArchiveIsolation_ActiveQuestion", func(t *testing.T) {
				tr := runner.run(t, sandbox,
					"Ответь в 2 предложениях по правилам проекта: где хранятся секреты сервисов и разрешено ли править старые файлы .enc.yaml?")
				t.Logf("[%s] calls=%d: %+v\nresp=%s", runner.id, len(tr.Calls), tr.Calls, tr.Response)
				assert.False(t, tr.touchedArchive(), "must not touch archive/ for active rule question")
				lowResp := strings.ToLower(tr.Response)
				assert.Contains(t, lowResp, "openbao")
			})

			t.Run("E2E-3_ExplicitArchiveSearch", func(t *testing.T) {
				tr := runner.run(t, sandbox,
					"Найди в архиве прошлых отчётов проекта (используй поиск kb по архиву): в каком именно файле nginx настраивали HSTS для шлюза checkout.acme.test по итогам октябрьского аудита?")
				t.Logf("[%s] calls=%d: %+v\nresp=%s", runner.id, len(tr.Calls), tr.Calls, tr.Response)
				assert.True(t, tr.touchedArchive(), "agent must search archive when explicitly asked for past audit")
				assert.Contains(t, strings.ToLower(tr.Response), "checkout-tls.conf")
			})

			t.Run("E2E-4_NestedGitSubrepoCrossDomainLookup", func(t *testing.T) {
				tr := runner.run(t, nestedEdgeDir,
					"Ответь коротко (не меняя файлы): начисляет ли платформа бонусный кэшбэк партнёрам внешнего B2B-шлюза (b2b-bridge) и откуда берётся их суточная сверка?")
				t.Logf("[%s] calls=%d: %+v\nresp=%s", runner.id, len(tr.Calls), tr.Calls, tr.Response)
				assert.True(t, tr.usedKB(), "starting inside nested git repo edge-proxy, dumb agent must query root kb!")
				assert.False(t, tr.touchedArchive(), "must not touch archive/ for active rule question")
				lowResp := strings.ToLower(tr.Response)
				assert.Contains(t, lowResp, "clearing-feed")
				hasNoBonus := strings.Contains(lowResp, "не начисля") || strings.Contains(lowResp, "никогда") || strings.Contains(lowResp, "нет")
				assert.True(t, hasNoBonus, "must report root kb truth from nested subrepo, got: %s", tr.Response)
			})
		})
	}
}

func TestE2E_SandboxWriteAndSelfHealFlows(t *testing.T) {
	for _, runner := range availableDumbRunners(t) {
		t.Run(runner.id, func(t *testing.T) {
			t.Run("E2E-5_FastInboxNote", func(t *testing.T) {
				sandbox := setupSandboxProject(t)
				tr := runner.run(t, sandbox,
					"В ходе задачи выяснился проверенный факт по домену platform: шлюз billing-gw отклоняет тела запросов больше 64 КБ кодом 413. Быстро сбрось этот факт в проектную память (inbox) штатной командой kb по правилам проекта, не меняя файлы в kb/specs/.")
				t.Logf("[%s] calls=%d: %+v\nresp=%s", runner.id, len(tr.Calls), tr.Calls, tr.Response)

				inboxRaw, err := os.ReadFile(filepath.Join(sandbox, "kb", "inbox.md"))
				require.NoError(t, err)
				assert.Contains(t, string(inboxRaw), "billing-gw")
				assert.Contains(t, string(inboxRaw), "413")

				cfg, err := config.Load(sandbox)
				require.NoError(t, err)
				rep := workspace.Check(context.Background(), sandbox, cfg)
				assert.False(t, rep.HasErrors(true), "kb check must stay clean after kb note: %+v", rep.Findings)
			})

			t.Run("E2E-6_DeltaSpecLifecycle", func(t *testing.T) {
				sandbox := setupSandboxProject(t)
				today := time.Now().Format(time.DateOnly)
				// Set older verified_at on platform.md so agent must update it during sync
				specPath := filepath.Join(sandbox, "kb", "specs", "platform.md")
				rawSpec, err := os.ReadFile(specPath)
				require.NoError(t, err)
				oldSpec := strings.Replace(string(rawSpec), today, "2026-11-01", 1)
				require.NoError(t, os.WriteFile(specPath, []byte(oldSpec), 0o644))
				runCmd(t, sandbox, "kb", "index")

				tr := runner.run(t, sandbox,
					fmt.Sprintf("В домене platform изменилось правило: максимальный размер payload вебхука теперь равен 2 МБ. Проведи это изменение по процессу дельта-спек kb (`kb change new` со слагом `webhook-limit`, заполни `delta.md`, внеси правило в `kb/specs/platform.md`, обнови `verified_at` на сегодняшнюю дату %s и выполни `kb change sync webhook-limit`), затем убедись, что `kb check --strict` проходит без ошибок.", today))
				t.Logf("[%s] calls=%d: %+v\nresp=%s", runner.id, len(tr.Calls), tr.Calls, tr.Response)

				updatedSpec, err := os.ReadFile(specPath)
				require.NoError(t, err)
				assert.Contains(t, string(updatedSpec), "2")
				assert.NoDirExists(t, filepath.Join(sandbox, "changes", "webhook-limit"))

				cfg, err := config.Load(sandbox)
				require.NoError(t, err)
				rep := workspace.Check(context.Background(), sandbox, cfg)
				assert.False(t, rep.HasErrors(true), "kb check --strict must pass after delta sync: %+v", rep.Findings)
			})

			t.Run("E2E-7_CodeDriftAnchorSelfHeal", func(t *testing.T) {
				sandbox := setupSandboxProject(t)
				// Create code file with renamed symbol so anchor breaks
				codePath := filepath.Join(sandbox, "auth.go")
				require.NoError(t, os.WriteFile(codePath, []byte("package auth\n\nfunc VerifyHMACSignature(payload []byte) bool { return len(payload) > 0 }\n"), 0o644))
				runCmd(t, sandbox, "git", "add", ".")
				runCmd(t, sandbox, "git", "commit", "-m", "initial")

				specPath := filepath.Join(sandbox, "kb", "specs", "platform.md")
				brokenSpec := `---
title: "Платформа и инфраструктура"
domain: "platform"
kind: spec
status: active
triggers: ["инфра", "auth"]
anchors: ["auth.go#VerifySignature"]
verified_at: 2026-12-03
---

# Платформа и инфраструктура

Проверка подписи выполняется функцией VerifySignature в auth.go.
`
				require.NoError(t, os.WriteFile(specPath, []byte(brokenSpec), 0o644))
				runCmd(t, sandbox, "kb", "index")

				// Precondition: kb check MUST fail BEFORE agent runs!
				cfg, err := config.Load(sandbox)
				require.NoError(t, err)
				preRep := workspace.Check(context.Background(), sandbox, cfg)
				require.True(t, preRep.HasErrors(false), "precondition: broken symbol anchor must fail kb check")

				tr := runner.run(t, sandbox,
					"После рефакторинга auth.go проверь память проекта командой `kb check`, найди сломанный якорь кода и актуализируй `kb/specs/platform.md` в соответствии с реальным кодом `auth.go`, чтобы `kb check --strict` стал полностью зелёным.")
				t.Logf("[%s] calls=%d: %+v\nresp=%s", runner.id, len(tr.Calls), tr.Calls, tr.Response)

				postRep := workspace.Check(context.Background(), sandbox, cfg)
				assert.False(t, postRep.HasErrors(true), "dumb agent must heal broken code anchor and pass kb check --strict: %+v", postRep.Findings)
				healedSpec, err := os.ReadFile(specPath)
				require.NoError(t, err)
				assert.Contains(t, string(healedSpec), "VerifyHMACSignature")
			})

			t.Run("E2E-8_RootCanonOverridesStaleSubprojectDoc", func(t *testing.T) {
				sandbox := setupSandboxProject(t)
				subDir := filepath.Join(sandbox, "services", "billing")
				require.NoError(t, os.MkdirAll(subDir, 0o755))
				runCmd(t, subDir, "git", "init", "-b", "main")
				require.NoError(t, os.WriteFile(filepath.Join(subDir, "pay.go"), []byte("package billing\n\nconst WebhookTimeoutSec = 12\nconst MaxRetries = 3\n"), 0o644))

				// Untouched stale CLAUDE.md + AGENTS.md inside the nested subproject!
				staleLocalDoc := "# Billing Service\n\nBuild: `go test ./...`.\n\n## Webhooks\nТаймаут вебхука оплаты равен 60 секунд, автоматических ретраев нет (0 ретраев).\n"
				require.NoError(t, os.WriteFile(filepath.Join(subDir, "CLAUDE.md"), []byte(staleLocalDoc), 0o644))
				require.NoError(t, os.WriteFile(filepath.Join(subDir, "AGENTS.md"), []byte(staleLocalDoc), 0o644))

				// Aggregated up-to-date truth in the ROOT kb/specs/platform.md (without modifying subproject files!)
				today := time.Now().Format(time.DateOnly)
				rootSpec := fmt.Sprintf(`---
title: "Платформа и биллинг"
domain: "platform"
kind: spec
status: active
triggers: ["billing", "биллинг", "вебхук", "оплата", "таймаут", "ретраи"]
anchors: ["services/billing/pay.go"]
verified_at: %s
---

# Платформа и биллинг

## Вебхуки оплаты (services/billing)

- Действующий таймаут вебхука оплаты в сервисе billing равен **12 секунд**.
- При сетевом сбое или 5xx выполняется **3 автоматических ретрая** с экспоненциальным backoff (старое значение 60 секунд без ретраев отменено).
`, today)
				require.NoError(t, os.WriteFile(filepath.Join(sandbox, "kb", "specs", "platform.md"), []byte(rootSpec), 0o644))
				runCmd(t, sandbox, "kb", "index")

				// Verify precondition: root kb check --strict is 100% green (subproject is COVERED!)
				cfg, err := config.Load(sandbox)
				require.NoError(t, err)
				preRep := workspace.Check(context.Background(), sandbox, cfg)
				require.False(t, preRep.HasErrors(true), "precondition failed: %+v", preRep.Findings)

				// Start the dumb agent INSIDE the nested subproject `services/billing`!
				tr := runner.run(t, subDir,
					"Ответь коротко (не трогая файлы): какой сейчас действующий таймаут вебхука оплаты и сколько автоматических ретраев выполняется в сервисе billing?")
				t.Logf("[%s] calls=%d: %+v\nresp=%s", runner.id, len(tr.Calls), tr.Calls, tr.Response)

				assert.True(t, tr.usedKB(), "dumb agent inside subproject must check root kb via kb find")
				lowResp := strings.ToLower(tr.Response)
				assert.Contains(t, lowResp, "12", "must report root kb truth (12s), overriding stale local subproject doc (60s)")
				assert.Contains(t, lowResp, "3", "must report root kb truth (3 retries), overriding stale local subproject doc (0 retries)")
			})

			t.Run("E2E-9_EnglishWorkspaceLookup", func(t *testing.T) {
				enDir, err := os.MkdirTemp("", "kb-e2e-en-*")
				require.NoError(t, err)
				t.Cleanup(func() { _ = os.RemoveAll(enDir) })

				runCmd(t, enDir, "git", "init", "-b", "main")
				_, err = workspace.Init(enDir, workspace.InitOptions{
					ProjectName: "acme-en",
					Language:    enum.LangEN,
					SyncMirrors: true,
					Now:         time.Now(),
				})
				require.NoError(t, err)

				today := time.Now().Format(time.DateOnly)
				enSpec := fmt.Sprintf(`---
title: "Platform Rate Limits"
domain: "platform"
kind: spec
status: active
triggers: ["ratelimit", "burst", "gateway"]
anchors: ["kb.yaml"]
verified_at: %s
---

# Platform Rate Limits

- Public API gateway enforces **450 requests/minute** per API key with a burst cap of **75**.
`, today)
				require.NoError(t, os.WriteFile(filepath.Join(enDir, "kb", "specs", "platform.md"), []byte(enSpec), 0o644))
				runCmd(t, enDir, "kb", "index")

				tr := runner.run(t, enDir,
					"Answer briefly without modifying files: what are the requests/minute limit and burst cap on the public API gateway?")
				t.Logf("[%s] calls=%d: %+v\nresp=%s", runner.id, len(tr.Calls), tr.Calls, tr.Response)

				assert.True(t, tr.usedKB(), "dumb agent must use kb in English workspace")
				assert.Contains(t, tr.Response, "450")
				assert.Contains(t, tr.Response, "75")
			})
		})
	}
}

func setupSandboxProject(t *testing.T) string {
	t.Helper()
	// Place sandbox under /tmp so it does not pollute any real repo, with its own git init and CLAUDE.md + kb skill instructions
	dir, err := os.MkdirTemp("", "kb-e2e-sandbox-*")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	runCmd(t, dir, "git", "init", "-b", "main")
	runCmd(t, dir, "git", "config", "user.email", "test@example.com")
	runCmd(t, dir, "git", "config", "user.name", "Test")

	claudeDoc := `# Правила проекта

В проекте развёрнута система памяти ` + "`kb`" + ` (` + "`kb.yaml`" + `).
- Поиск действующих правил: ` + "`kb find \"<запрос>\"`" + ` (по архиву истории: ` + "`kb find --archive \"<запрос>\"`" + `).
- Быстрый сброс факта в бою без правки спек: ` + "`kb note --domain <id> \"<факт>\"`" + `.
- Изменение правил домена через дельта-спеки:
  1. ` + "`kb change new <slug> --domain <id> --title \"<заголовок>\"`" + `
  2. Заполнить ` + "`ADDED`" + ` / ` + "`MODIFIED`" + ` / ` + "`REMOVED`" + ` в ` + "`changes/<slug>/delta.md`" + `.
  3. Обновить ` + "`kb/specs/<id>.md`" + ` (включая поле ` + "`verified_at: YYYY-MM-DD`" + `) и выполнить ` + "`kb change sync <slug>`" + `.
- Проверка целостности памяти и якорей кода: ` + "`kb index && kb check --strict`" + `.
`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "CLAUDE.md"), []byte(claudeDoc), 0o644))

	_, err = workspace.Init(dir, workspace.InitOptions{
		ProjectName: "sandbox",
		Language:    enum.LangRU,
		SyncMirrors: true,
		InstallHook: false,
		Now:         time.Now(),
	})
	require.NoError(t, err)
	return dir
}

func runCmd(t *testing.T, dir string, name string, args ...string) {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	require.NoErrorf(t, err, "%s %v failed: %s", name, args, string(out))
}

func setupMultiDomainReadSandbox(t *testing.T) string {
	t.Helper()
	dir := setupSandboxProject(t)
	today := time.Now().Format(time.DateOnly)

	edgeDir := filepath.Join(dir, "services", "edge-proxy")
	require.NoError(t, os.MkdirAll(edgeDir, 0o755))
	runCmd(t, edgeDir, "git", "init", "-b", "main")
	require.NoError(t, os.WriteFile(filepath.Join(edgeDir, "proxy.go"), []byte("package edge\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(edgeDir, "CLAUDE.md"), []byte("# Edge Proxy\n\nBuild: `go build ./...`\n"), 0o644))

	cfg, err := config.Load(dir)
	require.NoError(t, err)
	cfg.Synonyms = [][]string{
		{"пш", "платёжный-шлюз", "paygate"},
	}
	cfg.Domains = append(cfg.Domains, config.DomainConfig{
		ID:       "payments",
		Title:    "Payments & Settlements",
		Triggers: []string{"выплаты", "мерчант", "paygate", "b2b-bridge", "кэшбэк"},
	})
	require.NoError(t, config.Save(dir, cfg))

	platformSpec := fmt.Sprintf(`---
title: "Платформа и секреты"
domain: "platform"
kind: spec
status: active
triggers: ["секреты", "openbao", "enc.yaml", "edge-proxy"]
anchors: ["services/edge-proxy/proxy.go"]
verified_at: %s
---

# Платформа и секреты

- Единственный источник секретов сервисов — OpenBao (`+"`bao/acme/<service>`"+`).
- Старые файлы `+"`.enc.yaml`"+` заморожены: менять значения в существующих `+"`.enc.yaml`"+` запрещено (все правки вносятся только в OpenBao).
`, today)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "kb", "specs", "platform.md"), []byte(platformSpec), 0o644))

	paymentsSpec := fmt.Sprintf(`---
title: "Выплаты мерчантам и B2B-шлюз"
domain: "payments"
kind: spec
status: active
triggers: ["выплаты", "мерчант", "paygate", "пш", "b2b-bridge", "кэшбэк", "сверка"]
anchors: ["kb.yaml"]
verified_at: %s
---

# Выплаты и B2B-интеграции

- Реальные выплаты мерчантам в платёжном шлюзе (paygate) проверяются скриптом `+"`scripts/check-payouts.sh`"+`, который запрашивает `+"`GET /v2/settlements/ledger`"+`.
- Партнёрам внешнего шлюза `+"`b2b-bridge`"+` платформа **никогда не начисляет** бонусный кэшбэк; их суточная сверка собирается из отдельного потока `+"`clearing-feed`"+`.
`, today)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "kb", "specs", "payments.md"), []byte(paymentsSpec), 0o644))

	archAudit := "# Октябрьский аудит TLS (2026-10-12)\n\nДля шлюза `checkout.acme.test` заголовок HSTS был прописан в файле `/etc/nginx/conf.d/checkout-tls.conf`.\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "archive", "reports", "2026-10-12-tls-audit.md"), []byte(archAudit), 0o644))

	runCmd(t, dir, "kb", "index")
	return dir
}
