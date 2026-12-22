package agent

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/google/uuid"

	"agentgo/internal/db"
)

// SubagentDef is a persisted specialist agent profile (PyBot SubagentRegistry subset).
type SubagentDef struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Role         string `json:"role"`
	SystemPrompt string `json:"system_prompt"`
	ModelHint    string `json:"model_hint,omitempty"`
	Enabled      bool   `json:"enabled"`
	CreatedAt    int64  `json:"created_at"`
	UpdatedAt    int64  `json:"updated_at"`
	// Kind is "" for an agent, SubagentKindApp for a member that is one action of an app and SubagentKindTool for
	// one that is a tool: those run no model of their own, so they have no prompt; App and Action (or Tool) say
	// what they call and Args holds default request fields (a JSON object) that the task's own fields override.
	Kind   string `json:"kind,omitempty"`
	App    string `json:"app,omitempty"`
	Action string `json:"action,omitempty"`
	// Tool is what a SubagentKindTool member calls; Args are its default arguments.
	Tool string `json:"tool,omitempty"`
	Args string `json:"args,omitempty"`
}

// SubagentRegistry stores and resolves registered subagents.
type SubagentRegistry struct {
	db *sql.DB
}

func NewSubagentRegistry(conn *sql.DB) (*SubagentRegistry, error) {
	if err := db.Configure(conn); err != nil {
		return nil, err
	}
	r := &SubagentRegistry{db: conn}
	if err := r.migrate(); err != nil {
		return nil, err
	}
	return r, nil
}

func (r *SubagentRegistry) migrate() error {
	_, err := r.db.Exec(`
		CREATE TABLE IF NOT EXISTS subagents (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL UNIQUE,
			role TEXT,
			system_prompt TEXT NOT NULL,
			model_hint TEXT,
			enabled INTEGER NOT NULL DEFAULT 1,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		);
		CREATE INDEX IF NOT EXISTS idx_subagents_enabled ON subagents(enabled);
	`)
	if err != nil {
		return err
	}
	for _, col := range []string{"kind", "app", "action", "tool", "args"} {
		if err := r.addColumn(col); err != nil {
			return err
		}
	}
	return nil
}

// addColumn adds a text column the first table did not have, so a catalog written before app members still opens.
func (r *SubagentRegistry) addColumn(column string) error {
	rows, err := r.db.Query(`SELECT name FROM pragma_table_info('subagents')`)
	if err != nil {
		return err
	}
	have := false
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			return err
		}
		have = have || name == column
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	if have {
		return nil
	}
	_, err = r.db.Exec(`ALTER TABLE subagents ADD COLUMN ` + column + ` TEXT NOT NULL DEFAULT ''`)
	return err
}

const subagentColumns = `id, name, role, system_prompt, model_hint, enabled, created_at, updated_at, kind, app, action, tool, args`

type rowScanner interface{ Scan(dest ...any) error }

func scanSubagent(row rowScanner) (SubagentDef, error) {
	var d SubagentDef
	var en int
	var role, hint sql.NullString
	err := row.Scan(&d.ID, &d.Name, &role, &d.SystemPrompt, &hint, &en, &d.CreatedAt, &d.UpdatedAt, &d.Kind, &d.App, &d.Action, &d.Tool, &d.Args)
	d.Role, d.ModelHint, d.Enabled = role.String, hint.String, en != 0
	return d, err
}

func (r *SubagentRegistry) List(ctx context.Context, limit int) ([]SubagentDef, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := r.db.QueryContext(ctx, `SELECT `+subagentColumns+` FROM subagents ORDER BY name ASC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SubagentDef
	for rows.Next() {
		d, err := scanSubagent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (r *SubagentRegistry) Get(ctx context.Context, idOrName string) (SubagentDef, bool, error) {
	key := strings.TrimSpace(idOrName)
	if key == "" {
		return SubagentDef{}, false, nil
	}
	d, err := scanSubagent(r.db.QueryRowContext(ctx, `SELECT `+subagentColumns+` FROM subagents WHERE id = ? OR name = ? LIMIT 1`, key, key))
	if err == sql.ErrNoRows {
		return SubagentDef{}, false, nil
	}
	if err != nil {
		return SubagentDef{}, false, err
	}
	return d, true, nil
}

func (r *SubagentRegistry) Upsert(ctx context.Context, d SubagentDef) (SubagentDef, error) {
	now := time.Now().Unix()
	d.Name = strings.TrimSpace(d.Name)
	d.SystemPrompt = strings.TrimSpace(d.SystemPrompt)
	if err := normalizeAppMember(&d); err != nil {
		return SubagentDef{}, err
	}
	if d.Name == "" || d.SystemPrompt == "" {
		return SubagentDef{}, errSubagentInvalid
	}
	if d.ID == "" {
		d.ID = "sub_" + uuid.New().String()[:8]
	}
	if d.CreatedAt == 0 {
		d.CreatedAt = now
	}
	d.UpdatedAt = now
	en := 0
	if d.Enabled {
		en = 1
	}
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO subagents (`+subagentColumns+`)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET
			name=excluded.name, role=excluded.role, system_prompt=excluded.system_prompt,
			model_hint=excluded.model_hint, enabled=excluded.enabled, updated_at=excluded.updated_at,
			kind=excluded.kind, app=excluded.app, action=excluded.action, tool=excluded.tool, args=excluded.args`,
		d.ID, d.Name, d.Role, d.SystemPrompt, d.ModelHint, en, d.CreatedAt, d.UpdatedAt, d.Kind, d.App, d.Action, d.Tool, d.Args)
	return d, err
}

func (r *SubagentRegistry) Delete(ctx context.Context, idOrName string) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM subagents WHERE id = ? OR name = ?`, idOrName, idOrName)
	return err
}

func (r *SubagentRegistry) ResolveIDs(ctx context.Context, ids []string) ([]SubagentDef, error) {
	if len(ids) == 0 {
		return r.ListEnabled(ctx, 8)
	}
	var out []SubagentDef
	for _, id := range ids {
		d, ok, err := r.Get(ctx, id)
		if err != nil {
			return nil, err
		}
		if ok && d.Enabled {
			out = append(out, d)
		}
	}
	return out, nil
}

func (r *SubagentRegistry) ListEnabled(ctx context.Context, limit int) ([]SubagentDef, error) {
	if limit <= 0 {
		limit = 8
	}
	rows, err := r.db.QueryContext(ctx, `SELECT `+subagentColumns+` FROM subagents WHERE enabled = 1 ORDER BY name ASC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SubagentDef
	for rows.Next() {
		d, err := scanSubagent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// SeedDefaults inserts society-of-mind style presets when table is empty.
func (r *SubagentRegistry) SeedDefaults(ctx context.Context) (int, error) {
	presets := []SubagentDef{
		{Name: "researcher", Role: "研究员", SystemPrompt: "你是研究员子智能体：收集事实、列要点，避免臆测。", Enabled: true},
		{Name: "critic", Role: "质疑者", SystemPrompt: "你是质疑者子智能体：找漏洞、风险与反例，简洁有力。", Enabled: true},
		{Name: "synthesizer", Role: "综合者", SystemPrompt: "你是综合者子智能体：合并多方观点为可执行结论。", Enabled: true},
		{Name: "app_builder", Role: "应用构建", SystemPrompt: "你是应用构建专家。优先建议主 Agent 调用 build_inner_app_iteratively；需要细改文件时用 update_inner_app_file + verify_inner_app。", Enabled: true},
		{Name: "rpa_orchestrator", Role: "RPA编排专家", SystemPrompt: "你是基于 OpenIPA 的分布式 RPA 自动化与桌面执行专家。你善于通过 open_ipa_* 系列 MCP 工具探查工作流工程、单步调试、截屏感知桌面状态、置顶应用窗口以及调度任务到分布式集群节点。遇到执行故障时，你会主动调用 open_ipa_diagnose_failure 诊断自愈并建议断点重试。", Enabled: true},
	}
	inserted := 0
	for _, p := range presets {
		var exists int
		_ = r.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM subagents WHERE name = ?`, p.Name).Scan(&exists)
		if exists == 0 {
			if _, err := r.Upsert(ctx, p); err != nil {
				return inserted, err
			}
			inserted++
		}
	}
	return inserted, nil
}

var errSubagentInvalid = errString("subagent: name and system_prompt required")

type errString string

func (e errString) Error() string { return string(e) }
