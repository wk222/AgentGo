package bridge

import (
	"path/filepath"
	"strings"
	"time"

	"agentgo/internal/im"
	"agentgo/internal/notifyprefs"
	"agentgo/internal/scheduler"
	"agentgo/internal/taskhub"
)

// notifyPrefsStore is the person's push preferences, kept in the data folder. It is created on first
// use, so the scheduler and the agent's tool share one store whichever starts first.
func (r *Runtime) notifyPrefsStore() *notifyprefs.Store {
	r.notifyPrefsOnce.Do(func() {
		r.notifyPrefs = notifyprefs.Open(filepath.Join(r.dataDir, "notify-preferences.json"))
	})
	return r.notifyPrefs
}

// holdScheduled keeps a due job back during quiet hours when its run would be delivered to a phone
// chat (a conversation that came from an IM channel). Runs that stay on the desktop are not held:
// nothing buzzes there.
func (r *Runtime) holdScheduled(j scheduler.Job, now time.Time) (time.Time, bool) {
	if _, _, ok := im.ParseSessionID(j.SessionID); !ok {
		return time.Time{}, false
	}
	return r.notifyPrefsStore().Get().QuietUntil(now)
}

// withPushPreference adds the person's note about what they want to be messaged about to the prompt
// of a scheduled run, so a run that could send something proactive knows what to leave out.
func withPushPreference(input, note string) string {
	note = strings.TrimSpace(note)
	if note == "" {
		return input
	}
	return input + "\n\n（用户的推送偏好：" + note + "。需要主动给用户发消息或推送时先对照这条，用户不想收的内容不要发；这条偏好不改变你该完成的任务本身。）"
}

// jobOutcome says how the latest run of a job went, from the background task it started:
// "" (never ran or unknown), running, completed, failed, cancelled, interrupted (the program stopped
// before it finished). It reports the run, not that a message reached anyone's phone.
func (r *Runtime) jobOutcome(j scheduler.Job) (status, errMsg string) {
	if j.LastTaskID == "" || r.taskHub == nil {
		return "", ""
	}
	t, err := r.taskHub.Get(j.LastTaskID)
	if err != nil {
		return "", ""
	}
	switch t.Status {
	case taskhub.StatusQueued, taskhub.StatusRunning:
		for _, a := range r.taskHub.Active() {
			if a.ID == t.ID {
				return "running", ""
			}
		}
		return "interrupted", ""
	case taskhub.StatusFailed:
		return "failed", t.Error
	}
	return t.Status, ""
}
