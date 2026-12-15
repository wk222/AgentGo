package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"agentgo/internal/applog"
	"agentgo/internal/capability"
	"agentgo/internal/channels"
	"agentgo/internal/engine"
	"agentgo/internal/memory"
	"agentgo/internal/sessions"
	"agentgo/internal/tools"
)

// --- Sessions ---

func (s *AppService) ListSessions() []map[string]any {
	ctx := context.Background()
	list, err := s.rt.Sessions().List(ctx, 100)
	if err != nil {
		applog.Session("ListSessions err=%v", err)
		return nil
	}
	out := s.sessionRows(ctx, list)
	applog.Session("ListSessions count=%d", len(out))
	return out
}

// ListSessionsPage returns one page of conversations, newest first. The sidebar
// pages through them instead of stopping at the first hundred, and total lets it
// know whether there is another page without asking for one.
func (s *AppService) ListSessionsPage(offset, limit int) map[string]any {
	ctx := context.Background()
	offset, limit = normalizePage(offset, limit, 100)
	list, total, err := s.rt.Sessions().ListPage(ctx, offset, limit)
	if err != nil {
		applog.Session("ListSessionsPage offset=%d limit=%d err=%v", offset, limit, err)
		return map[string]any{"success": false, "error": err.Error()}
	}
	rows := s.sessionRows(ctx, list)
	applog.Session("ListSessionsPage offset=%d limit=%d count=%d total=%d", offset, limit, len(rows), total)
	return map[string]any{
		"success": true, "sessions": rows, "total": total,
		"offset": offset, "limit": limit, "has_more": offset+len(rows) < total,
	}
}

// normalizePage clamps a requested page to something a query can use.
func normalizePage(offset, limit, defaultLimit int) (int, int) {
	if offset < 0 {
		offset = 0
	}
	if limit <= 0 {
		limit = defaultLimit
	}
	return offset, limit
}

// sessionRows maps stored sessions to the rows the sidebar reads.
func (s *AppService) sessionRows(ctx context.Context, list []sessions.Session) []map[string]any {
	out := make([]map[string]any, 0, len(list))
	names := s.rt.projectNames(ctx)
	for _, x := range list {
		row := map[string]any{
			"id": x.ID, "title": x.Title, "updated_at": x.UpdatedAt,
			"message_count": x.MessageCount,
		}
		if x.ParentID != "" { // a fork: where it came from, for the lineage line
			row["parent_id"], row["parent_title"], row["parent_gone"] = x.ParentID, x.ParentTitle, x.ParentGone
		}
		if x.ExpertID != "" { // opened as an expert: the sidebar shows which
			row["expert_id"] = x.ExpertID
		}
		if x.ProjectID != "" || x.ProjectRoot != "" { // which project it runs in; "" for an old, unbound one
			row["project_id"], row["project_root"] = x.ProjectID, x.ProjectRoot
			if name := names[x.ProjectID]; name != "" {
				row["project_name"] = name
			}
		}
		out = append(out, row)
	}
	return out
}

func (s *AppService) NewSession(title string) map[string]any {
	ctx := context.Background()
	sess, err := s.rt.Sessions().Create(ctx, title)
	if err != nil {
		applog.Session("NewSession err=%v", err)
		return map[string]any{"success": false, "error": err.Error()}
	}
	// A new conversation belongs to the project the workspace root is in.
	if id, root := s.rt.ActiveProject(); id != "" && root != "" {
		if err := s.rt.Sessions().SetProject(ctx, sess.ID, id, root); err != nil {
			applog.Session("NewSession project err=%v", err)
		} else {
			sess.ProjectID, sess.ProjectRoot = id, root
		}
	}
	applog.Session("NewSession id=%s title=%q", sess.ID, sess.Title)
	return map[string]any{
		"success": true,
		"id":      sess.ID,
		"session": sess,
	}
}

// DeleteSession removes a chat session and its messages from SQLite. A run still
// in flight for that session is stopped first: it would keep working for the rest
// of its timeout and write into rows that no longer exist. cancelled says the stop
// was signalled; stopped says the run had actually left when the rows went.
func (s *AppService) DeleteSession(sessionID string) map[string]any {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return map[string]any{"success": false, "error": "empty session_id"}
	}
	ctx := context.Background()
	cancelled, stopped := s.rt.stopSession(sessionID)
	s.rt.forgetSession(ctx, sessionID)
	if err := s.rt.Sessions().Delete(ctx, sessionID); err != nil {
		applog.Session("DeleteSession id=%s err=%v", sessionID, err)
		return map[string]any{"success": false, "error": err.Error(), "cancelled": cancelled, "stopped": stopped}
	}
	applog.Session("DeleteSession id=%s cancelled=%t stopped=%t", sessionID, cancelled, stopped)
	return map[string]any{"success": true, "id": sessionID, "cancelled": cancelled, "stopped": stopped}
}

// DeleteSessionsBatch removes multiple chat sessions in one IPC round-trip. Runs
// of the deleted sessions are stopped first, for the same reason as DeleteSession.
func (s *AppService) DeleteSessionsBatch(sessionIDs []string) map[string]any {
	ctx := context.Background()
	cancelled, stopped := s.rt.stopSessions(sessionIDs)
	for _, id := range sessionIDs {
		s.rt.forgetSession(ctx, id)
	}
	deleted, err := s.rt.Sessions().DeleteBatch(ctx, sessionIDs)
	if err != nil {
		applog.Session("DeleteSessionsBatch err=%v", err)
		return map[string]any{"success": false, "error": err.Error(), "deleted": deleted, "cancelled": cancelled, "stopped": stopped}
	}
	applog.Session("DeleteSessionsBatch count=%d/%d cancelled=%d stopped=%d", deleted, len(sessionIDs), cancelled, stopped)
	return map[string]any{"success": true, "deleted": deleted, "cancelled": cancelled, "stopped": stopped}
}

// DeleteOtherSessions removes every session in SQLite except keepSessionID (across the entire DB, not just top 100).
// Turns running for the sessions being removed are stopped first.
func (s *AppService) DeleteOtherSessions(keepSessionID string) map[string]any {
	ctx := context.Background()
	keepSessionID = strings.TrimSpace(keepSessionID)
	keep := cleanRunSessionID(keepSessionID)
	var targets []string
	for _, id := range s.rt.runningSessionIDs() {
		if id != keep {
			targets = append(targets, id)
		}
	}
	cancelled, stopped := s.rt.stopSessions(targets)
	for _, id := range targets {
		s.rt.forgetSession(ctx, id)
	}
	deleted, err := s.rt.Sessions().DeleteAllExcept(ctx, keepSessionID)
	if err != nil {
		applog.Session("DeleteOtherSessions keep=%s err=%v", keepSessionID, err)
		return map[string]any{"success": false, "error": err.Error(), "deleted": deleted}
	}
	applog.Session("DeleteOtherSessions keep=%s deleted=%d cancelled=%d stopped=%d/%d", keepSessionID, deleted, cancelled, stopped, len(targets))
	return map[string]any{"success": true, "deleted": deleted, "keep_id": keepSessionID, "cancelled": cancelled, "stopped": deletesAllStopped(len(targets), stopped)}
}

// DeleteSessionsByTitle removes all sessions matching title across the entire SQLite DB.
// Their turns are stopped first.
func (s *AppService) DeleteSessionsByTitle(title string, keepSessionID string) map[string]any {
	ctx := context.Background()
	ids, err := s.rt.Sessions().SessionIDsByTitle(ctx, title, keepSessionID)
	if err != nil {
		applog.Session("DeleteSessionsByTitle title=%q err=%v", title, err)
		return map[string]any{"success": false, "error": err.Error(), "deleted": 0}
	}
	cancelled, stopped := s.rt.stopSessions(ids)
	for _, id := range ids {
		s.rt.forgetSession(ctx, id)
	}
	deleted, err := s.rt.Sessions().DeleteBatch(ctx, ids)
	if err != nil {
		applog.Session("DeleteSessionsByTitle title=%q err=%v", title, err)
		return map[string]any{"success": false, "error": err.Error(), "deleted": deleted, "cancelled": cancelled, "stopped": deletesAllStopped(len(ids), stopped)}
	}
	applog.Session("DeleteSessionsByTitle title=%q keep=%s deleted=%d cancelled=%d stopped=%d", title, keepSessionID, deleted, cancelled, stopped)
	return map[string]any{"success": true, "deleted": deleted, "cancelled": cancelled, "stopped": deletesAllStopped(len(ids), stopped)}
}

// deletesAllStopped says whether every session named for deletion has no run left.
func deletesAllStopped(total, stopped int) bool { return total == 0 || stopped == total }

// GetSessionMessages returns {session_id, messages, count} so the UI can verify IPC echoed the requested id.
func (s *AppService) GetSessionMessages(sessionID string) map[string]any {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		applog.Warn("GetSessionMessages called with empty session_id")
		return map[string]any{"session_id": "", "messages": []map[string]any{}, "count": 0}
	}
	ctx := context.Background()
	msgs, err := s.rt.Sessions().GetMessages(ctx, sessionID, 200)
	if err != nil {
		applog.Session("GetSessionMessages id=%s err=%v", sessionID, err)
		return map[string]any{"session_id": sessionID, "messages": []map[string]any{}, "count": 0, "error": err.Error()}
	}
	p := s.projectMessages(ctx, sessionID, msgs)
	if len(p.rows) > 0 || p.skipped > 0 {
		applog.Session("GetSessionMessages want=%s db_total=%d returned=%d skipped_wrong_sid=%d types=%s sid_counts=%s",
			sessionID, len(msgs), len(p.rows), p.skipped, applog.FormatCounts(p.byType), applog.FormatCounts(p.bySid))
	} else {
		applog.Session("GetSessionMessages want=%s empty (db_total=%d skipped=%d)", sessionID, len(msgs), p.skipped)
	}
	return map[string]any{
		"session_id": sessionID,
		"messages":   p.rows,
		"count":      len(p.rows),
	}
}

// GetSessionMessagesPage returns one page of a conversation's transcript. offset
// counts from the newest message, so offset 0 is the page shown first; inside the
// page the messages stay oldest first. total is the whole transcript's length, so
// a client can tell whether older messages are left.
func (s *AppService) GetSessionMessagesPage(sessionID string, offset, limit int) map[string]any {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		applog.Warn("GetSessionMessagesPage called with empty session_id")
		return map[string]any{"session_id": "", "messages": []map[string]any{}, "count": 0, "total": 0}
	}
	offset, limit = normalizePage(offset, limit, 200)
	ctx := context.Background()
	msgs, total, err := s.rt.Sessions().GetMessagesPage(ctx, sessionID, offset, limit)
	if err != nil {
		applog.Session("GetSessionMessagesPage id=%s offset=%d err=%v", sessionID, offset, err)
		return map[string]any{"session_id": sessionID, "messages": []map[string]any{}, "count": 0, "total": 0, "error": err.Error()}
	}
	p := s.projectMessages(ctx, sessionID, msgs)
	applog.Session("GetSessionMessagesPage want=%s offset=%d limit=%d page=%d total=%d returned=%d types=%s",
		sessionID, offset, limit, len(msgs), total, len(p.rows), applog.FormatCounts(p.byType))
	return map[string]any{
		"session_id": sessionID,
		"messages":   p.rows,
		"count":      len(p.rows),
		"total":      total,
		"offset":     offset,
		"limit":      limit,
		"has_more":   offset+len(p.rows) < total,
	}
}

// messageProjection is the UI's view of a transcript slice, plus the counters
// the session log reports.
type messageProjection struct {
	rows    []map[string]any
	skipped int
	bySid   map[string]int
	byType  map[string]int
}

// projectMessages turns stored rows into what the UI reads. Approval and question
// state is resolved afresh: transcript metadata describes the original pause, and
// the decision belongs to the approval queue.
func (s *AppService) projectMessages(ctx context.Context, sessionID string, msgs []sessions.Message) messageProjection {
	p := messageProjection{
		rows:   make([]map[string]any, 0, len(msgs)),
		bySid:  map[string]int{},
		byType: map[string]int{},
	}
	for _, m := range msgs {
		if m.SessionID != "" {
			p.bySid[m.SessionID]++
		}
		if m.SessionID != "" && m.SessionID != sessionID {
			p.skipped++
			continue
		}
		msgType := m.Type
		if msgType == "" {
			msgType = "text"
		}
		p.byType[msgType]++
		row := map[string]any{
			"role": m.Role, "type": msgType, "content": m.Content,
			"session_id": m.SessionID,
		}
		if m.MetaJSON != "" {
			_ = json.Unmarshal([]byte(m.MetaJSON), &row)
			row["type"] = msgType
			row["session_id"] = m.SessionID
		}
		// Transcript metadata describes the original pause. Decisions belong to
		// the approval queue and must be projected afresh after a UI reload.
		if msgType == "approval" && s.rt.Approvals() != nil {
			if id, _ := row["approval_id"].(string); id != "" {
				if req, err := s.rt.Approvals().GetRequest(ctx, id); err == nil && req != nil {
					row["status"] = req.Status
					row["resolved"] = req.Status != "pending"
				} else if s.rt.pending != nil {
					if _, ok := s.rt.pending.Get(id); !ok {
						row["resolved"] = true
					}
				}
			}
		}
		if msgType == "question" {
			if id, _ := row["approval_id"].(string); id != "" && s.rt.pending != nil {
				if _, ok := s.rt.pending.Get(id); !ok {
					row["resolved"] = true
				}
			}
			if row["data"] == nil {
				if argStr, ok := row["arguments"].(string); ok && strings.TrimSpace(argStr) != "" {
					var parsed map[string]any
					if err := json.Unmarshal([]byte(argStr), &parsed); err == nil && len(parsed) > 0 {
						if rawChoices, ok := parsed["choices"].(string); ok && strings.TrimSpace(rawChoices) != "" {
							var arr []string
							if json.Unmarshal([]byte(rawChoices), &arr) == nil {
								parsed["choices"] = arr
							}
						}
						row["data"] = parsed
					}
				}
			}
		}
		if msgType == "aui" {
			applog.A2UI("db row want=%s component=%v data_json_len=%d",
				sessionID, row["component"], len(fmt.Sprint(row["data_json"])))
		}
		p.rows = append(p.rows, row)
	}
	return p
}

// --- Workspace ---

// sanitizeWorkspaceRel cleans a UI-supplied relative path and rejects escapes.
func sanitizeWorkspaceRel(relPath string) (string, error) {
	return cleanWorkspaceRel(relPath, false)
}

// WorkspaceFileDiff computes a git diff and also returns the two text snapshots
// required by Monaco's DiffEditor. Deleted files use an empty modified snapshot;
// untracked files use an empty original snapshot.
func (s *AppService) WorkspaceFileDiff(relPath string) map[string]any {
	root := s.rt.WorkspaceRoot()
	clean, err := sanitizeWorkspaceRel(relPath)
	if err != nil {
		return map[string]any{"success": false, "error": err.Error()}
	}

	_, full, err := workspaceFullPath(root, clean, false)
	if err != nil {
		return map[string]any{"success": false, "error": err.Error()}
	}
	modifiedBytes, readErr := os.ReadFile(full)
	if readErr != nil && !os.IsNotExist(readErr) {
		return map[string]any{"success": false, "error": readErr.Error()}
	}
	modifiedContent := string(modifiedBytes)

	diffOut, err := runGit(root, "diff", "--no-color", "HEAD", "--", clean)
	if err != nil {
		// Repo may have no commits yet, or git/repo unavailable — surface it.
		applog.Warn("WorkspaceFileDiff path=%s err=%v", clean, err)
		return map[string]any{"success": false, "error": err.Error()}
	}

	untracked := false
	if strings.TrimSpace(diffOut) == "" {
		if st, e := runGit(root, "status", "--porcelain", "--", clean); e == nil {
			untracked = strings.HasPrefix(strings.TrimSpace(st), "??")
		}
	}

	originalContent := ""
	if !untracked {
		if headContent, showErr := runGit(root, "show", "HEAD:"+clean); showErr == nil {
			originalContent = headContent
		}
	}

	added, removed := 0, 0
	for _, ln := range strings.Split(diffOut, "\n") {
		switch {
		case strings.HasPrefix(ln, "+++"), strings.HasPrefix(ln, "---"):
			// file headers — ignore
		case strings.HasPrefix(ln, "+"):
			added++
		case strings.HasPrefix(ln, "-"):
			removed++
		}
	}

	return map[string]any{
		"success":          true,
		"path":             clean,
		"diff":             diffOut,
		"added":            added,
		"removed":          removed,
		"untracked":        untracked,
		"has_changes":      strings.TrimSpace(diffOut) != "" || untracked,
		"original_content": originalContent,
		"modified_content": modifiedContent,
	}
}

func (s *AppService) SetWorkspaceRoot(path string) map[string]any {
	info, err := s.rt.SetWorkspaceRoot(path)
	if err != nil {
		return s.workspaceSwitchFailure(err)
	}
	return workspaceInfoMap(info)
}

// workspaceSwitchFailure is what a refused switch looks like on the wire. It
// names who is holding the workspace, so the UI can offer a jump to that
// conversation instead of only printing "2 runs in progress".
func (s *AppService) workspaceSwitchFailure(err error) map[string]any {
	out := map[string]any{"success": false, "error": err.Error()}
	if errors.Is(err, ErrWorkspaceBusy) {
		holders := s.rt.WorkspaceBusyHolders()
		out["busy"] = true
		out["running"] = holders.Running
		out["waiting"] = holders.Waiting
		// Titles make the message readable; the ids stay for the jump.
		if named := s.holderTitles(holders); len(named) > 0 {
			out["holders"] = named
			out["error"] = err.Error() + "（" + strings.Join(named, "、") + "）"
		}
	}
	return out
}

func workspaceInfoMap(info WorkspaceInfo) map[string]any {
	return map[string]any{
		"success":             true,
		"root":                info.Root,
		"name":                info.Name,
		"git_root":            info.GitRoot,
		"branch":              info.Branch,
		"dirty_count":         info.DirtyCount,
		"is_git":              info.IsGit,
		"writable":            info.Writable,
		"warning":             info.Warning,
		"preview_limit_bytes": info.PreviewLimitBytes,
		"watch_mode":          info.WatchMode,
	}
}

// holderTitles turns busy session ids into "标题" strings for a message a person can
// read. An id with no title in the list keeps its id, so nothing silently vanishes.
func (s *AppService) holderTitles(h BusyHolders) []string {
	ids := append(append([]string{}, h.Running...), h.Waiting...)
	if len(ids) == 0 || s.rt == nil || s.rt.Sessions() == nil {
		return nil
	}
	list, err := s.rt.Sessions().List(context.Background(), 200)
	if err != nil {
		return nil
	}
	titles := make(map[string]string, len(list))
	for _, x := range list {
		if x.Title != "" {
			titles[x.ID] = x.Title
		}
	}
	out := make([]string, 0, len(ids))
	seen := map[string]bool{}
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		if t := titles[id]; t != "" {
			out = append(out, t)
		} else {
			out = append(out, id)
		}
	}
	return out
}

// --- Memory pipeline ---

func (s *AppService) ListMemories(limit int) []memory.Record {
	ctx := context.Background()
	rows, _ := s.rt.memStore.ListActive(ctx, limit)
	return rows
}

func (s *AppService) MemoryFeedback(id string, signal string) map[string]any {
	ctx := context.Background()
	kind := memory.FeedbackKind(signal)
	if err := s.rt.Memory().Feedback(ctx, id, kind); err != nil {
		return map[string]any{"success": false, "error": err.Error()}
	}
	return map[string]any{"success": true}
}

func (s *AppService) MemoryGC() map[string]any {
	ctx := context.Background()
	p := s.rt.memoryPipeline()
	if p == nil {
		return map[string]any{"success": false, "error": "pipeline unavailable"}
	}
	n, err := p.RunGC(ctx, 30, 0.4)
	if err != nil {
		return map[string]any{"success": false, "error": err.Error()}
	}
	return map[string]any{"success": true, "archived": n}
}

func (s *AppService) MemoryDistill(scope string) map[string]any {
	ctx := context.Background()
	p := s.rt.memoryPipeline()
	if p == nil {
		return map[string]any{"success": false, "error": "pipeline unavailable"}
	}
	if scope == "" {
		scope = "session"
	}
	summary, err := p.Distill(ctx, scope, 20)
	if err != nil {
		return map[string]any{"success": false, "error": err.Error()}
	}
	return map[string]any{"success": true, "summary": summary}
}

func (s *AppService) MemoryContextPrompt(scope string) map[string]any {
	ctx := context.Background()
	if s.rt.Memory() == nil {
		return map[string]any{"success": false, "error": "memory unavailable"}
	}
	scope = strings.TrimSpace(scope)
	if scope == "" {
		scope = "global"
	}
	prompt, err := s.rt.Memory().ContextPrompt(ctx, scope)
	if err != nil {
		return map[string]any{"success": false, "error": err.Error()}
	}
	return map[string]any{"success": true, "scope": scope, "prompt": prompt}
}

// --- Capability / Skills / Channels / Gateway (read-only status views) ---

// ListCapabilities exposes the capability bus to the settings UI.
func (s *AppService) ListCapabilities(kind string) []map[string]any {
	grants := s.rt.CapabilityBus().List(kind)
	out := make([]map[string]any, 0, len(grants))
	for _, g := range grants {
		out = append(out, map[string]any{
			"id": g.ID, "kind": g.Kind, "name": g.Name, "scope": g.Scope, "metadata": g.Metadata,
		})
	}
	return out
}

// GetCapabilityInventory renders everything this AgentGo can do as one
// machine-readable document, for another agent, a script, or the "what can it do"
// view. format is "json" (default) or "text".
//
// withSchemas adds each tool's parameter JSON Schema: knowing a tool exists is not
// enough to call it, and a caller that has to guess the argument names will guess
// wrong. It is opt-in because it multiplies the size of the document.
//
// This reports; it never grants. Governance still decides every call.
func (s *AppService) GetCapabilityInventory(format string, withSchemas bool) map[string]any {
	includeSchemas := withSchemas
	if s.rt == nil {
		return map[string]any{"success": false, "error": "runtime unavailable"}
	}
	bus := s.rt.CapabilityBus()
	summary := "Local-first desktop agent runtime: governed tools, workflows, inner apps, experts and channels."
	var inv capability.Inventory
	if includeSchemas {
		inv = bus.BuildInventoryWithSchemas("agentgo", summary, s.toolSchema)
	} else {
		inv = bus.BuildInventory("agentgo", summary)
	}
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "text":
		return map[string]any{"success": true, "format": "text", "text": inv.Text()}
	case "", "json":
		b, err := inv.JSON()
		if err != nil {
			return map[string]any{"success": false, "error": err.Error()}
		}
		return map[string]any{
			"success": true, "format": "json",
			"inventory": inv, "json": string(b),
			"counts": inv.Counts, "with_schemas": includeSchemas,
		}
	default:
		return map[string]any{"success": false, "error": "format must be json or text"}
	}
}

// toolSchema returns one registered tool's parameter JSON Schema, or nil when the
// tool is unknown or declares none.
func (s *AppService) toolSchema(name string) json.RawMessage {
	if s.rt == nil {
		return nil
	}
	reg := s.rt.ToolRegistry()
	if reg == nil {
		return nil
	}
	t, ok := reg.Get(name)
	if !ok || t == nil {
		return nil
	}
	info, err := t.Info(context.Background())
	if err != nil || info == nil || info.ParamsOneOf == nil {
		return nil
	}
	js, err := info.ParamsOneOf.ToJSONSchema()
	if err != nil || js == nil {
		return nil
	}
	b, err := json.Marshal(js)
	if err != nil {
		return nil
	}
	return b
}

func (s *AppService) ListChannels() []channels.ChannelStatus {
	return channels.DefaultStatuses()
}

func (s *AppService) GetGatewayStatus() map[string]any {
	return s.sseGatewayStatus()
}

func (s *AppService) ListRegisteredTools() []string {
	ctx := context.Background()
	if s.rt.AgentRunner() == nil {
		return nil
	}
	return s.rt.AgentRunner().ToolNames(ctx)
}

// SendMessageWithSession attaches session persistence + ReAct when possible.
func (s *AppService) SendMessageWithSession(sessionID, userText string, images []string) SendMessageResult {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		applog.Warn("SendMessageWithSession empty session_id (desktop fallback)")
		return s.SendMessage(userText)
	}
	applog.IPC("SendMessageWithSession", "enter session=%s len=%d", sessionID, len(userText))
	res := sendResultFromEngine(s.rt.runEngineTurn(context.Background(), engine.RunRequest{
		Engine: EinoEngineID, SessionID: sessionID, Input: userText, Images: images,
		UseSessionProject: true, // opening a conversation chooses the project it belongs to
	}, nil))
	s.emitPendingMessages(sessionID, res.Messages)
	return res
}

// SteerSession provides mid-flight guidance/instruction to a running agent task (Codex parity).
func (s *AppService) SteerSession(sessionID, instruction string) map[string]any {
	sessionID = strings.TrimSpace(sessionID)
	instruction = strings.TrimSpace(instruction)
	if sessionID == "" || instruction == "" {
		return map[string]any{"success": false, "error": "session_id and instruction required"}
	}
	runner := s.rt.AgentRunner()
	if runner == nil {
		return map[string]any{"success": false, "error": "agent runner unavailable"}
	}
	if runner.SteerSessionRun(sessionID, instruction) {
		// A steer is the person redirecting the agent mid-run: the strongest
		// correction signal there is, and it costs no new permission to keep.
		s.rt.ObserveSteer(sessionID, instruction)
		applog.IPC("SteerSession", "queued steer for session=%s: %q", sessionID, instruction)
		if s.eventsOn() {
			s.emit("chat:steered", map[string]any{
				"session_id":  sessionID,
				"instruction": instruction,
			})
		}
		return map[string]any{"success": true, "steered": true}
	}
	return map[string]any{"success": false, "steered": false, "reason": "session not actively running"}
}

// CancelA2UIInteraction unblocks a render_ui tool waiting on interact_id (stop button / new session).
func (s *AppService) CancelA2UIInteraction(interactID string) map[string]any {
	interactID = strings.TrimSpace(interactID)
	if interactID == "" {
		return map[string]any{"success": false, "error": "interact_id required"}
	}
	if s.rt.A2UIStore() == nil {
		return map[string]any{"success": false, "error": "A2UI store unavailable"}
	}
	s.rt.A2UIStore().Cancel(interactID)
	return map[string]any{"success": true}
}

func (s *AppService) ResolveA2UIInteraction(interactID string, action string, dataJSON string) map[string]any {
	if s.rt.A2UIStore() == nil {
		return map[string]any{"success": false, "error": "A2UI store unavailable"}
	}
	var data []byte
	if dataJSON != "" {
		data = []byte(dataJSON)
	}
	res := tools.InteractionResult{
		InteractID: interactID,
		Action:     action,
		Data:       data,
	}
	if err := s.rt.A2UIStore().Resolve(interactID, res); err != nil {
		return map[string]any{"success": false, "error": err.Error()}
	}
	return map[string]any{"success": true}
}
