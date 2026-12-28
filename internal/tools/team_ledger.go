package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"agentgo/internal/teamledger"
	"agentgo/internal/workspace"

	"github.com/cloudwego/eino/components/tool/utils"
)

// ledgers shares one Ledger per data directory between the tool and the
// auto-committing producers (channel sends): a fact committed anywhere must
// be visible everywhere in the same process.
var ledgers sync.Map // dataDir -> *teamledger.Ledger

// LedgerFor opens the shared team ledger root for a data directory.
func LedgerFor(dataDir string) (*teamledger.Ledger, error) {
	if v, ok := ledgers.Load(dataDir); ok {
		return v.(*teamledger.Ledger), nil
	}
	l, err := teamledger.Open(dataDir + "/teamledger")
	if err != nil {
		return nil, err
	}
	actual, _ := ledgers.LoadOrStore(dataDir, l)
	return actual.(*teamledger.Ledger), nil
}

// CloseLedgersForTest releases every open book; production ledgers live for
// the process lifetime, tests use this so Windows releases the files.
func CloseLedgersForTest() {
	ledgers.Range(func(k, v any) bool {
		v.(*teamledger.Ledger).Close()
		ledgers.Delete(k)
		return true
	})
}

// ledgerScope resolves which book this turn writes in: the scoped workspace
// root when the turn has one, the unscoped book otherwise.
func ledgerScope(ctx context.Context) string {
	if root, ok := workspace.WorkspaceRootFromContext(ctx); ok {
		return root
	}
	return ""
}

type teamLedgerInput struct {
	Action  string `json:"action" jsonschema:"required,description='log' (record or update a tracked issue)\, 'issues' (list open/improved tracked issues)\, or 'entries' (facts committed by tools — sends that really happened)"`
	Subject string `json:"subject,omitempty" jsonschema:"description=For log: what is being tracked (a system\, a project\, a recurring problem)"`
	Aspect  string `json:"aspect,omitempty" jsonschema:"description=For log: which aspect of the subject this row tracks"`
	Value   string `json:"value,omitempty" jsonschema:"description=For log: the latest observed state\, in evidence words not verdicts"`
	Status  string `json:"status,omitempty" jsonschema:"description=For log: open | improved | closed | muted — close only when fresh evidence confirms"`
	DueAt   string `json:"due_at,omitempty" jsonschema:"description=For log: optional follow-up deadline (ISO date)"`
	All     bool   `json:"all,omitempty" jsonschema:"description=For issues: include closed/muted rows"`
}

// RegisterTeamLedgerTool wires the team's shared notebook.
func RegisterTeamLedgerTool(r *Registry, dataDir string) error {
	if _, err := LedgerFor(dataDir); err != nil {
		return err
	}
	t, err := utils.InferTool("team_ledger",
		"The team's shared notebook, per project. Two halves with different authors: "+
			"issues (log/issues actions) are tracked open loops — you write them, keyed by subject+aspect so the "+
			"same real-world thing accumulates history across sessions instead of being re-described every time; "+
			"entries are facts committed BY TOOLS (a channel send that really went out) — read them to learn what "+
			"the team actually did, never claim you sent something that has no entry. Status lifecycle: open → "+
			"improved → closed needs fresh evidence each step; feedback saying 'fixed' is a clue, not a fact.",
		func(ctx context.Context, in teamLedgerInput) (string, error) {
			l, err := LedgerFor(dataDir)
			if err != nil {
				return "", err
			}
			scope := ledgerScope(ctx)
			switch strings.TrimSpace(in.Action) {
			case "log":
				key, err := l.UpsertIssue(ctx, scope, in.Subject, in.Aspect, in.Value, in.Status, in.DueAt)
				if err != nil {
					return "", err
				}
				b, _ := json.Marshal(map[string]any{"key": key, "scope": scope})
				return string(b), nil
			case "issues":
				rows, err := l.ListIssues(ctx, scope, in.All)
				if err != nil {
					return "", err
				}
				if rows == nil {
					rows = []teamledger.Issue{}
				}
				b, _ := json.Marshal(map[string]any{"issues": rows, "scope": scope})
				return string(b), nil
			case "entries":
				rows, err := l.Entries(ctx, scope, 20)
				if err != nil {
					return "", err
				}
				if rows == nil {
					rows = []teamledger.Entry{}
				}
				b, _ := json.Marshal(map[string]any{"entries": rows, "scope": scope})
				return string(b), nil
			}
			return "", fmt.Errorf("action 只能是 log / issues / entries")
		})
	if err != nil {
		return err
	}
	r.AddTool(t)
	return nil
}
