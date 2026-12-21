package bridge

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"strings"
	"time"

	"agentgo/internal/applog"
)

const shadowExpertPrefix = "shadow-"

// ShadowAnswer asks one question the way a team member would answer it with a candidate prompt, in a throwaway
// conversation: the member's real settings (project brief, note, knowledge) are used and only the role prompt is
// swapped. The conversation and its expert file are deleted afterwards, so only the returned text is kept.
// The caller reads the answer; nothing here delivers it anywhere.
func (s *AppService) ShadowAnswer(agentID, prompt, task string) map[string]any {
	fail := func(format string, a ...any) map[string]any {
		return map[string]any{"success": false, "error": fmt.Sprintf(format, a...)}
	}
	rt := s.rt
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	store, reg, st := rt.teamStore(), rt.subagentRegistry(), rt.Sessions()
	dir := rt.expertOptions().UserDir
	if store == nil || reg == nil || st == nil || dir == "" {
		return fail("%v", errTeamStoreUnavailable)
	}
	projectID, _ := rt.ActiveProject()
	profile, err := store.Profile(ctx, projectID)
	if err != nil || profile == nil {
		return fail("读不到团队档案：%v", err)
	}
	defs, err := reg.List(ctx, 200)
	if err != nil {
		return fail("读不到成员：%v", err)
	}
	for _, def := range defs {
		if def.ID != agentID {
			continue
		}
		def.SystemPrompt = prompt
		sum := sha256.Sum256([]byte(agentID + "\x00" + prompt + "\x00" + task + "\x00" + time.Now().String()))
		expertID := shadowExpertPrefix + hex.EncodeToString(sum[:5])
		text := memberExpertMarkdown(def, profile.Brief, profile.MemberNotes[agentID], profile.Knowledge[agentID])
		path, _, werr := writeTeamExpertFile(dir, expertID, text)
		if werr != nil {
			return fail("影子专家文件写不出：%v", werr)
		}
		defer os.Remove(path)

		sess, cerr := st.Create(ctx, "影子评估·"+def.Name)
		if cerr != nil {
			return fail("建不了临时会话：%v", cerr)
		}
		defer func() { _ = st.Delete(context.Background(), sess.ID) }()
		if cerr := st.SetExpert(ctx, sess.ID, expertID); cerr != nil {
			return fail("临时会话绑不上影子专家：%v", cerr)
		}
		if projectID != "" {
			if r := s.AssignSessionProject(sess.ID, projectID); r["success"] == false {
				return fail("临时会话进不了项目：%v", r["error"])
			}
		}
		_ = s.SetSessionModeForSession(sess.ID, "assistant", "deep")
		res := s.RunEngineSync("", sess.ID, task, nil, nil)
		if res.Error != "" {
			return fail("%s", res.Error)
		}
		answer := ""
		for _, m := range res.Messages {
			if m.Role == "assistant" && strings.TrimSpace(m.Content) != "" {
				answer = m.Content
			}
		}
		applog.Session("ShadowAnswer agent=%s expert=%s answer_bytes=%d", agentID, expertID, len(answer))
		return map[string]any{"success": true, "answer": answer}
	}
	return fail("没有这个成员：%s", agentID)
}
