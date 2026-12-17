package bridge

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentgo/internal/apps"

	_ "modernc.org/sqlite"
)

func declaredProcessApp(t *testing.T, withStart bool) apps.InnerApp {
	t.Helper()
	d := apps.AppDeclaration{
		Name:        "report-bot",
		Description: "把日报发到群里",
		Kind:        "process",
		BaseURL:     "http://127.0.0.1:17890",
		Actions: []apps.AppActionDeclaration{
			{Name: "list_groups", Method: "GET", Path: "/api/groups", Description: "列出群", ReadOnly: true},
			{Name: "send_report", Method: "POST", Path: "/api/send", Description: "发送日报", Mutating: true, Risk: "HIGH"},
		},
		Source: filepath.Join(t.TempDir(), apps.AppManifestFileName),
	}
	if withStart {
		d.Start = &apps.AppStart{Command: []string{"python", "my server.py"}}
	}
	if err := d.Validate(); err != nil {
		t.Fatal(err)
	}
	app := d.ToInnerApp()
	app.ID = "app:report-bot"
	return app
}

func TestProcessAppRowSaysWhatItDoesAndWhatItCosts(t *testing.T) {
	row := processAppRow(declaredProcessApp(t, true), apps.Status{})

	actions := row["actions"].([]processActionRow)
	if len(actions) != 2 || actions[0].Name != "list_groups" || actions[1].Name != "send_report" {
		t.Fatalf("actions should keep the declared order: %+v", actions)
	}
	if actions[0].Mutating || !actions[1].Mutating {
		t.Fatalf("only send_report changes something: %+v", actions)
	}
	if actions[1].Risk != "high" {
		t.Fatalf("risk is lower-cased for the screen: %q", actions[1].Risk)
	}
	if actions[1].Description != "发送日报" {
		t.Fatalf("description lost: %q", actions[1].Description)
	}
	if row["can_start"] != true {
		t.Fatal("a program that declares a start command can be started")
	}
	// The screen shows this before running it, so a part with a space must stay one visible part.
	if got := row["command"]; got != `python "my server.py"` {
		t.Fatalf("command line shown to the person: %v", got)
	}
	if row["running"] != false {
		t.Fatal("nothing started it")
	}
}

func TestProcessAppRowWithoutStartCommandCannotBeStarted(t *testing.T) {
	row := processAppRow(declaredProcessApp(t, false), apps.Status{})
	if row["can_start"] != false {
		t.Fatal("no start command, so this runtime cannot start it")
	}
	if _, has := row["command"]; has {
		t.Fatal("there is no command to show")
	}
}

func TestProcessAppRowCarriesRunningStateAndHowItEnded(t *testing.T) {
	started := time.Unix(1_700_000_000, 0)
	running := processAppRow(declaredProcessApp(t, true), apps.Status{Running: true, PID: 4321, URL: "http://127.0.0.1:17890", Started: started})
	if running["running"] != true || running["pid"] != 4321 || running["url"] != "http://127.0.0.1:17890" {
		t.Fatalf("running state not carried: %+v", running)
	}
	if running["started_at"] != int64(1_700_000_000) {
		t.Fatalf("started_at: %v", running["started_at"])
	}
	exited := processAppRow(declaredProcessApp(t, true), apps.Status{Exit: "exit status 1", Started: started})
	if exited["running"] != false || exited["exit"] != "exit status 1" {
		t.Fatalf("an ended program says how: %+v", exited)
	}
}

func TestProcessAppIPCSaysSoWhenTheFeatureIsOff(t *testing.T) {
	s := &AppService{rt: (&Runtime{}).bindProactive()}
	for name, out := range map[string]map[string]any{
		"start":  s.StartProcessApp("report-bot", false),
		"stop":   s.StopProcessApp("report-bot"),
		"verify": s.VerifyProcessApp("report-bot"),
	} {
		if out["success"] != false {
			t.Fatalf("%s: should fail when the service is off: %+v", name, out)
		}
		if msg, _ := out["error"].(string); !strings.Contains(msg, "AGENTGO_PROCESS_APPS") {
			t.Fatalf("%s: the error should name the switch so it can be found: %q", name, msg)
		}
	}
	list := s.ListProcessApps()
	if list["success"] != true || list["enabled"] != false {
		t.Fatalf("with no store the list is empty and disabled: %+v", list)
	}
}

func TestListProcessAppsOnlyListsProcessAppsAndShowsWhatIsRunning(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	store, err := apps.NewStore(db)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := store.Upsert(ctx, declaredProcessApp(t, true)); err != nil {
		t.Fatal(err)
	}
	if err := store.Upsert(ctx, apps.InnerApp{ID: "app:notes", Name: "notes", Kind: "ui", Enabled: true}); err != nil {
		t.Fatal(err)
	}

	rt := (&Runtime{appStore: store}).bindProactive()
	s := &AppService{rt: rt}

	off := s.ListProcessApps()
	if off["enabled"] != false {
		t.Fatalf("no service yet: %+v", off)
	}
	rows := off["apps"].([]map[string]any)
	if len(rows) != 1 || rows[0]["name"] != "report-bot" {
		t.Fatalf("only the process app is listed, even with the feature off: %+v", rows)
	}

	rt.processApps.Store(&apps.ProcessAppService{Store: store, Supervisor: apps.NewSupervisor()})
	on := s.ListProcessApps()
	if on["enabled"] != true {
		t.Fatalf("service present: %+v", on)
	}
	if got := on["apps"].([]map[string]any)[0]["running"]; got != false {
		t.Fatalf("nothing is running: %v", got)
	}
}

func TestStopProcessAppWithNothingRunningIsNotAnError(t *testing.T) {
	rt := (&Runtime{}).bindProactive()
	rt.processApps.Store(&apps.ProcessAppService{Supervisor: apps.NewSupervisor()})
	out := (&AppService{rt: rt}).StopProcessApp("report-bot")
	if out["success"] != true || out["stopped"] != false {
		t.Fatalf("stopping what is not running succeeds and says nothing was stopped: %+v", out)
	}
}
