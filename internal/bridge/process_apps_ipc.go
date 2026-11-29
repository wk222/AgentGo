package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"agentgo/internal/apps"
)

// The desktop's view of process apps: the local programs the agent builds (agentgo-app.json, aap/1) and the
// four things a person does with one - see what exists, start it, stop it, check it. They run on the same
// ProcessAppService as the agent's tools, so a program started here is the one the agent will find running,
// and a program the agent started shows as running here.
//
// Starting is host execution. The agent's tools ask before every start; here the person is the one pressing
// the button, so the screen is what must show the command line before it runs.

const (
	processListLimit    = 200
	processStartBudget  = 90 * time.Second // the program's own ready wait (20 s by default, up to 600) plus a port move
	processVerifyBudget = 60 * time.Second
)

var errProcessAppsOff = errors.New("process apps are switched off (AGENTGO_PROCESS_APPS=0), so programs cannot be started from here")

// processActionRow is one thing a program can be asked to do, with what it costs.
type processActionRow struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	// Mutating says the action changes something outside the program (sends, writes, deletes).
	Mutating bool `json:"mutating"`
	// Risk is low, medium, high or critical as the declaration states it; empty when it does not say.
	Risk string `json:"risk"`
}

// processAppRow is what the screen shows for one process app. It is a pure function of the stored app and
// the supervisor's status, so the wording of "running", "stopped" and "cannot start" can be tested.
func processAppRow(app apps.InnerApp, st apps.Status) map[string]any {
	actions := make([]processActionRow, 0, len(app.Exports))
	for _, name := range app.Exports {
		row := processActionRow{Name: name}
		if p, ok := apps.ProcessActionPolicyOf(app, name); ok {
			row.Description = p.Description
			row.Mutating = p.Mutating
			row.Risk = strings.ToLower(p.Risk)
		}
		actions = append(actions, row)
	}
	row := map[string]any{
		"name":        app.Name,
		"description": app.Description,
		"enabled":     app.Enabled,
		"actions":     actions,
		"can_start":   false,
		"running":     st.Running,
		"pid":         st.PID,
		"url":         st.URL,
		"exit":        st.Exit,
		"log_path":    st.LogPath,
		"source":      app.Metadata["app.source"],
	}
	if !st.Started.IsZero() {
		row["started_at"] = st.Started.Unix()
	}
	if start, ok := apps.ProcessStartOf(app); ok {
		row["can_start"] = true
		row["command"] = start.CommandLine()
		row["dir"] = start.Dir
		row["env_names"] = start.EnvNames()
	}
	return row
}

func (s *AppService) processService() (*apps.ProcessAppService, error) {
	if s == nil || s.rt == nil {
		return nil, errors.New("runtime unavailable")
	}
	svc := s.rt.processApps.Load()
	if svc == nil {
		return nil, errProcessAppsOff
	}
	return svc, nil
}

// ListProcessApps lists the process apps in the store with whether this runtime is running each one.
// enabled is false when the feature is off: the programs are still listed, but nothing can be started.
func (s *AppService) ListProcessApps() map[string]any {
	if s == nil || s.rt == nil || s.rt.appStore == nil {
		return map[string]any{"success": true, "enabled": false, "apps": []map[string]any{}}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	list, err := s.rt.appStore.List(ctx, processListLimit)
	if err != nil {
		return map[string]any{"success": false, "error": err.Error()}
	}
	svc := s.rt.processApps.Load()
	rows := make([]map[string]any, 0, len(list))
	for _, app := range list {
		if !strings.EqualFold(strings.TrimSpace(app.Kind), "process") {
			continue
		}
		var st apps.Status
		if svc != nil && svc.Supervisor != nil {
			st = svc.Supervisor.Status(app.Name)
		}
		rows = append(rows, processAppRow(app, st))
	}
	return map[string]any{"success": true, "enabled": svc != nil, "apps": rows}
}

// asMap turns a service result into the map the screen reads; ok mirrors the result's own verdict.
func asMap(v any, ok bool) map[string]any {
	out := map[string]any{}
	if b, err := json.Marshal(v); err == nil {
		_ = json.Unmarshal(b, &out)
	}
	out["success"] = ok
	return out
}

// StartProcessApp starts a program (restart: stop the copy this runtime holds first). The screen has
// already shown the person the command line; the program is the one declared in agentgo-app.json.
func (s *AppService) StartProcessApp(name string, restart bool) map[string]any {
	svc, err := s.processService()
	if err != nil {
		return map[string]any{"success": false, "error": err.Error()}
	}
	ctx, cancel := context.WithTimeout(context.Background(), processStartBudget)
	defer cancel()
	out, err := svc.Start(ctx, strings.TrimSpace(name), restart)
	if err != nil {
		return map[string]any{"success": false, "error": err.Error()}
	}
	return asMap(out, out.OK)
}

// StopProcessApp ends the program this runtime started, and everything it started.
func (s *AppService) StopProcessApp(name string) map[string]any {
	svc, err := s.processService()
	if err != nil {
		return map[string]any{"success": false, "error": err.Error()}
	}
	out := svc.Stop(strings.TrimSpace(name))
	return asMap(out, out.OK)
}

// VerifyProcessApp checks a running program against its declaration and the protocol.
func (s *AppService) VerifyProcessApp(name string) map[string]any {
	svc, err := s.processService()
	if err != nil {
		return map[string]any{"success": false, "error": err.Error()}
	}
	ctx, cancel := context.WithTimeout(context.Background(), processVerifyBudget)
	defer cancel()
	out, err := svc.Verify(ctx, strings.TrimSpace(name))
	if err != nil {
		return map[string]any{"success": false, "error": err.Error()}
	}
	// success means the check ran; whether the program passed is ok.
	m := asMap(out, true)
	return m
}
