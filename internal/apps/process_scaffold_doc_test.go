package apps

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The top of the generated server.py is what lets an agent write handlers without reading the whole kit. Reading
// the kit cost it most of its turn budget (it is almost 20 KB, and it read it in pieces), so the list there has to
// stay complete: whatever a handler can reach in the kit is named in the file the agent is already editing.
func TestTheHandlerCheatSheetNamesEverythingAHandlerCanUse(t *testing.T) {
	kitRaw, err := processTemplates.ReadFile("templates/aap_kit.py")
	if err != nil {
		t.Fatal(err)
	}
	kit := string(kitRaw)
	dir := filepath.Join(t.TempDir(), "report-sender")
	if _, err := ScaffoldProcessApp(sampleScaffold(dir)); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "server.py"))
	if err != nil {
		t.Fatal(err)
	}
	sheet := string(raw)

	// Everything on ctx. app and action are plumbing: the handler is already told which action it is.
	internal := map[string]bool{"app": true, "action": true}
	start := strings.Index(kit, "class Context(object):")
	end := strings.Index(kit, "class Rejected(")
	if start < 0 || end < start {
		t.Fatal("the kit's Context class moved; update this test")
	}
	ctxBlock := kit[start:end]
	var members []string
	for _, m := range regexp.MustCompile(`self\.([a-z_]+) = `).FindAllStringSubmatch(ctxBlock, -1) {
		members = append(members, m[1])
	}
	for _, m := range regexp.MustCompile(`def ([a-z_]+)\(self`).FindAllStringSubmatch(ctxBlock, -1) {
		if m[1] != "__init__" {
			members = append(members, m[1])
		}
	}
	if len(members) < 4 {
		t.Fatalf("found only %v on Context; the pattern no longer matches the kit", members)
	}
	for _, name := range members {
		if internal[name] {
			continue
		}
		if !strings.Contains(sheet, "ctx."+name) {
			t.Errorf("the kit gives a handler ctx.%s but server.py does not say so", name)
		}
	}

	// Every option of field().
	sig := regexp.MustCompile(`def field\(([^)]*)\)`).FindStringSubmatch(kit)
	if sig == nil {
		t.Fatal("the kit's field() moved; update this test")
	}
	for _, param := range strings.Split(sig[1], ",") {
		name := strings.TrimSpace(strings.SplitN(param, "=", 2)[0])
		if name == "" || name == "type_" || name == "required" || name == "description" {
			continue // the template already writes these on every field
		}
		if !strings.Contains(sheet, name) {
			t.Errorf("field() takes %s but server.py does not mention it", name)
		}
	}

	// And the two names a handler imports to refuse a request.
	for _, name := range []string{"Rejected", "error("} {
		if !strings.Contains(sheet, name) {
			t.Errorf("server.py never mentions %s", name)
		}
	}
}

// verify_process_app previews each changing action with its own example, on an app that holds no data. Every live
// run that failed its first verification failed there (an example naming an id that does not exist, a target
// outside the allow-list), and each spent three calls on the same repair. The sheet and the skill say it up front.
func TestTheAgentIsToldWhatVerificationDoesWithItsExamples(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "report-sender")
	res, err := ScaffoldProcessApp(sampleScaffold(dir))
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(filepath.Join(res.Dir, "server.py"))
	sheet := string(raw)
	for _, want := range []string{"example=", "holds no data yet", "read-only one as a plain call", "may not exist yet", "not_found"} {
		if !strings.Contains(sheet, want) {
			t.Errorf("server.py does not say %q", want)
		}
	}
	skill, err := os.ReadFile(filepath.Join("..", "skills", "builtin", "process-app", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"`example`", "只读动作当普通调用", "`not_found`"} {
		if !strings.Contains(string(skill), want) {
			t.Errorf("the process-app skill does not say %s", want)
		}
	}
}

// The port is the runtime's to choose. A skill or a note that still told the agent to edit it would undo the
// move-off-a-taken-port behaviour one hand-edit at a time.
func TestNothingTellsTheAgentToEditThePort(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "report-sender")
	res, err := ScaffoldProcessApp(sampleScaffold(dir))
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(filepath.Join(res.Dir, "server.py"))
	if !strings.Contains(string(raw), "port is not yours to edit") {
		t.Error("server.py should say the port is not the agent's to edit")
	}
}
