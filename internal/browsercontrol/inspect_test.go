package browsercontrol

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLongSourceIsReadInPagesByCharacter(t *testing.T) {
	s := strings.Repeat("中", 25) // multi-byte: pages are counted in characters
	text, total, off, cut := pageText(s, 0, 10)
	if text != strings.Repeat("中", 10) || total != 25 || off != 0 || !cut {
		t.Fatalf("%q %d %d %v", text, total, off, cut)
	}
	text, _, off, cut = pageText(s, 20, 10)
	if text != strings.Repeat("中", 5) || off != 20 || cut {
		t.Fatalf("%q %d %v", text, off, cut)
	}
	if text, _, off, _ = pageText(s, 999, 10); text != "" || off != 25 {
		t.Fatalf("%q %d", text, off)
	}
	if _, _, _, cut = pageText(strings.Repeat("x", maxInspectChars+5), 0, 10*maxInspectChars); !cut {
		t.Fatal("the answer size is not bounded")
	}
}

func TestInspectRefusesWhatItCannotAnswerBeforeLookingAtAnyPage(t *testing.T) {
	c := New(Config{})
	if _, err := c.Inspect(opCtx(t), InspectQuery{What: "styles"}); err == nil || !strings.Contains(err.Error(), "selector") {
		t.Fatalf("err = %v", err)
	}
	if _, err := c.Inspect(opCtx(t), InspectQuery{What: "dom"}); err == nil || !strings.Contains(err.Error(), "html, outline or styles") {
		t.Fatalf("err = %v", err)
	}
	if _, err := c.Inspect(opCtx(t), InspectQuery{}); err == nil || !strings.Contains(err.Error(), "no page is open") {
		t.Fatalf("looking started a browser, or said something else: %v", err)
	}
}

const inspectPage = `<!doctype html><html><head><meta charset="utf-8"><title>Inspect</title>
<style>
.save { background-color: rgb(0, 128, 0); color: white; padding: 4px 8px; }
#hidden-note { display: none; }
@media (min-width: 100px) { button.save { font-weight: 700; } }
</style>
<script>window.secretLogic = "do-not-read-by-default-" + 1;</script></head>
<body>
<div id="app" class="shell wide">
  <form id="login" action="/go" data-token="abc">
    <input name="user" value="amy">
    <input id="pw" name="pw" type="password" value="hunter2">
    <input type="hidden" name="csrf" value="tok123">
    <button class="save" id="save-btn" type="submit">保存</button>
  </form>
  <table id="t"><tbody><tr><td>a</td><td>b</td></tr><tr><td>c</td><td>d</td></tr></tbody></table>
  <p id="hidden-note">not shown</p>
  <img id="pic" src="data:image/png;base64,` + "AAAA" + `AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA">
</div>
<iframe id="inner" srcdoc="<p id='inside'>inside the frame</p>"></iframe>
</body></html>`

func inspectServer(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, inspectPage)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func TestTheAgentCanReadTheHTMLTheOutlineAndTheCSSOfAPage(t *testing.T) {
	c := newTestController(t)
	srv := inspectServer(t)
	ctx := opCtx(t)
	out, err := c.Open(ctx, srv.URL+"/")
	if err != nil {
		t.Fatal(err)
	}

	// HTML of one part: attributes and hidden fields are there; the password value and long data: addresses are not.
	r, err := c.Inspect(ctx, InspectQuery{Selector: "#login"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`<form id="login"`, `data-token="abc"`, `name="csrf" value="tok123"`, `class="save"`, `value="amy"`} {
		if !strings.Contains(r.Text, want) {
			t.Errorf("html lacks %q:\n%s", want, r.Text)
		}
	}
	if strings.Contains(r.Text, "hunter2") {
		t.Fatalf("a password value was returned:\n%s", r.Text)
	}
	r, _ = c.Inspect(ctx, InspectQuery{Selector: "#pic"})
	if strings.Contains(r.Text, "AAAAAAAAAA") || !strings.Contains(r.Text, "characters)") {
		t.Fatalf("a long data: address was returned in full:\n%s", r.Text)
	}

	// The whole page: scripts are left out unless asked for, styles stay.
	r, _ = c.Inspect(ctx, InspectQuery{MaxChars: maxInspectChars})
	if strings.Contains(r.Text, "do-not-read-by-default") || !strings.Contains(r.Text, "characters of script left out") || !strings.Contains(r.Text, ".save {") {
		t.Fatalf("whole page:\n%s", r.Text)
	}
	r, _ = c.Inspect(ctx, InspectQuery{Scripts: true, MaxChars: maxInspectChars})
	if !strings.Contains(r.Text, "do-not-read-by-default") {
		t.Fatalf("include_scripts did not include the script:\n%s", r.Text)
	}

	// A ref from the snapshot works like a selector.
	ref := refOf(t, out.Snapshot, `button "保存"`)
	r, err = c.Inspect(ctx, InspectQuery{Ref: ref})
	if err != nil || !strings.Contains(r.Text, `id="save-btn"`) {
		t.Fatalf("%v %+v", err, r)
	}

	// Outline: structure, not source; depth limits it and says how much is below.
	r, err = c.Inspect(ctx, InspectQuery{What: "outline", Selector: "#app", Depth: 1})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"div#app.shell.wide", "  form#login", "  table#t", "children", "p#hidden-note", "[display:none]"} {
		if !strings.Contains(r.Text, want) {
			t.Errorf("outline lacks %q:\n%s", want, r.Text)
		}
	}
	if strings.Contains(r.Text, "tbody") {
		t.Errorf("depth 1 went deeper:\n%s", r.Text)
	}

	// CSS: computed values and the rules that match, including the one inside @media.
	r, err = c.Inspect(ctx, InspectQuery{What: "styles", Selector: "button.save", Properties: []string{"background-color", "font-weight", "display"}})
	if err != nil || len(r.Items) != 1 {
		t.Fatalf("%v %+v", err, r)
	}
	it := r.Items[0]
	if it.Computed["background-color"] != "rgb(0, 128, 0)" || it.Computed["font-weight"] != "700" || it.Rect["width"] <= 0 {
		t.Fatalf("%+v", it)
	}
	rules := strings.Join(it.Rules, "\n")
	if !strings.Contains(rules, ".save") || !strings.Contains(rules, "font-weight: 700") || !strings.Contains(rules, "min-width") {
		t.Fatalf("matched rules:\n%s", rules)
	}
	if it.Attributes["id"] != "save-btn" {
		t.Fatalf("%+v", it.Attributes)
	}
	if r, _ = c.Inspect(ctx, InspectQuery{What: "styles", Selector: "#pw"}); r.Items[0].Attributes["value"] != "[hidden]" {
		t.Fatalf("password value in attributes: %+v", r.Items[0].Attributes)
	}

	// Into a frame of the same site; and the plain refusals.
	r, err = c.Inspect(ctx, InspectQuery{Frame: 1, Selector: "#inside"})
	if err != nil || !strings.Contains(r.Text, "inside the frame") {
		t.Fatalf("%v %+v", err, r)
	}
	if _, err = c.Inspect(ctx, InspectQuery{Frame: 3}); err == nil || !strings.Contains(err.Error(), "no frame number 3") {
		t.Fatalf("err = %v", err)
	}
	if _, err = c.Inspect(ctx, InspectQuery{Selector: "#nope"}); err == nil || !strings.Contains(err.Error(), "nothing on the page matches") {
		t.Fatalf("err = %v", err)
	}
	if _, err = c.Inspect(ctx, InspectQuery{Selector: "div["}); err == nil || !strings.Contains(err.Error(), "not a valid CSS selector") {
		t.Fatalf("err = %v", err)
	}

	// Long answers are cut and can be read on from where they stopped.
	first, _ := c.Inspect(ctx, InspectQuery{MaxChars: 200})
	if !first.Truncated || first.Total <= 200 {
		t.Fatalf("%+v", first)
	}
	next, _ := c.Inspect(ctx, InspectQuery{Offset: 200, MaxChars: 200})
	if next.Offset != 200 || next.Text == first.Text {
		t.Fatalf("offset did not move on: %+v", next)
	}
}
