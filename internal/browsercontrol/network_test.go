package browsercontrol

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTheLogKeepsTheLatestRequestsAndFollowsRedirects(t *testing.T) {
	l := newNetLog()
	l.start("a", "GET", "http://oa/api/list", "XHR", nil, false, "", 1.0, nil)
	l.response("a", 200, "application/json", nil)
	l.finish("a", 1.25, 512)
	rows, matching, recorded := l.list("", false, 30)
	if len(rows) != 1 || matching != 1 || recorded != 1 || rows[0].Status != 200 || rows[0].Ms != 250 || rows[0].Bytes != 512 || rows[0].Pending {
		t.Fatalf("%+v %d %d", rows, matching, recorded)
	}

	// A redirect is two requests with one browser id: the first ends with the redirect's status.
	l.start("r", "GET", "http://oa/old", "Document", nil, false, "", 2.0, nil)
	l.start("r", "GET", "http://oa/new", "Document", nil, false, "", 2.1, &netRedirect{status: 302})
	l.response("r", 200, "text/html", nil)
	l.finish("r", 2.2, 10)
	first, ok := l.get(2)
	if !ok || first.status != 302 || !first.redirectedTo || !first.done {
		t.Fatalf("%+v", first)
	}
	second, _ := l.get(3)
	if second.status != 200 || second.url != "http://oa/new" {
		t.Fatalf("%+v", second)
	}

	// Failure and pending states.
	l.start("f", "POST", "http://oa/api/save", "Fetch", nil, true, "", 3.0, nil)
	if rows, _, _ := l.list("save", false, 30); len(rows) != 1 || !rows[0].Pending {
		t.Fatalf("%+v", rows)
	}
	l.fail("f", 3.5, "net::ERR_CONNECTION_REFUSED")
	if rows, _, _ := l.list("save", false, 30); rows[0].Error != "ERR_CONNECTION_REFUSED" || rows[0].Pending {
		t.Fatalf("%+v", rows)
	}
}

func TestTheListHidesNoiseUntilAskedAndFiltersByAddressOrMethod(t *testing.T) {
	l := newNetLog()
	l.start("1", "GET", "http://oa/", "Document", nil, false, "", 1, nil)
	l.start("2", "GET", "http://oa/app.js", "Script", nil, false, "", 1, nil)
	l.start("3", "GET", "http://oa/logo.png", "Image", nil, false, "", 1, nil)
	l.start("4", "POST", "http://oa/api/save", "Fetch", nil, false, "", 1, nil)
	l.start("5", "GET", "http://oa/API/List", "XHR", nil, false, "", 1, nil)

	if rows, _, _ := l.list("", false, 30); len(rows) != 3 {
		t.Fatalf("default list: %+v", rows)
	}
	if rows, _, _ := l.list("", true, 30); len(rows) != 5 {
		t.Fatalf("all: %+v", rows)
	}
	if rows, _, _ := l.list("/api/", false, 30); len(rows) != 2 {
		t.Fatalf("filter is not case-sensitive: %+v", rows)
	}
	if rows, _, _ := l.list("post", false, 30); len(rows) != 1 || rows[0].Method != "POST" {
		t.Fatalf("method filter: %+v", rows)
	}
	// The latest ones win when there are more than the limit.
	rows, matching, _ := l.list("", true, 2)
	if len(rows) != 2 || matching != 5 || rows[1].ID != 5 {
		t.Fatalf("%+v %d", rows, matching)
	}
	l.clear()
	if _, _, recorded := l.list("", true, 30); recorded != 0 {
		t.Fatal("clear left requests behind")
	}
}

func TestTheLogIsBoundedAndTheOldestGoFirst(t *testing.T) {
	l := newNetLog()
	for i := 0; i < maxNetEntries+25; i++ {
		l.start(fmt.Sprint("r", i), "GET", fmt.Sprint("http://oa/", i), "XHR", nil, false, "", 1, nil)
	}
	_, _, recorded := l.list("", true, 1)
	if recorded != maxNetEntries {
		t.Fatalf("recorded %d", recorded)
	}
	if _, ok := l.get(1); ok {
		t.Fatal("the oldest request is still there")
	}
	if _, ok := l.get(maxNetEntries + 25); !ok {
		t.Fatal("the newest request is gone")
	}
}

func TestSignInHeadersAndPasswordFieldsAreNeverShown(t *testing.T) {
	h := redactHeaders(map[string]any{
		"Authorization": "Bearer abc", "Cookie": "sid=1", "Set-Cookie": "sid=2", "X-CSRF-Token": "zzz",
		"X-Api-Secret": "s", "Content-Type": "application/json", "Accept": "*/*",
	})
	for _, k := range []string{"Authorization", "Cookie", "Set-Cookie", "X-CSRF-Token", "X-Api-Secret"} {
		if h[k] != "[hidden]" {
			t.Errorf("%s = %q", k, h[k])
		}
	}
	if h["Content-Type"] != "application/json" || h["Accept"] != "*/*" {
		t.Errorf("harmless headers were changed: %v", h)
	}

	cases := map[string]string{
		`{"user":"a","password":"hunter2 x","n":1}`: `{"user":"a","password":"[hidden]","n":1}`,
		`user=a&password=hunter2&x=1`:               `user=a&password=[hidden]&x=1`,
		`{"pwd": "p\"q", "ok": true}`:               `{"pwd": "[hidden]", "ok": true}`,
		`user=a&loginPassword=zz`:                   `user=a&loginPassword=[hidden]`,
		`{"name":"plain"}`:                          `{"name":"plain"}`,
	}
	for in, want := range cases {
		if got := redactSecrets(in); got != want {
			t.Errorf("%s\n got %s\nwant %s", in, got, want)
		}
	}
}

func TestOnlyTextResponsesAreOfferedAsBodies(t *testing.T) {
	for m, want := range map[string]bool{
		"application/json": true, "text/html": true, "application/xml": true, "application/javascript": true,
		"application/x-www-form-urlencoded": true, "image/svg+xml": true, "": true,
		"image/png": false, "application/octet-stream": false, "application/pdf": false, "font/woff2": false,
	} {
		if isTextMIME(m) != want {
			t.Errorf("%q: %v", m, !want)
		}
	}
}

func TestLookingAtTheNetworkNeverStartsABrowser(t *testing.T) {
	c := New(Config{})
	if _, err := c.Network(opCtx(t), NetworkQuery{}); err == nil || !strings.Contains(err.Error(), "no page is open") {
		t.Fatalf("err = %v", err)
	}
}

const ajaxPage = `<!doctype html><html><head><meta charset="utf-8"><title>Ajax</title></head><body>
<button id="load" onclick="fetch('/api/orders?id=7',{headers:{'X-Trace':'t1'}}).then(r=>r.json()).then(j=>document.getElementById('out').textContent='total='+j.total)">Load orders</button>
<button id="login" onclick="fetch('/api/login',{method:'POST',headers:{'Content-Type':'application/json','Authorization':'Bearer topsecret'},body:JSON.stringify({user:'amy',password:'hunter2'})}).then(r=>r.text()).then(s=>document.getElementById('out').textContent=s)">Sign in</button>
<button id="logo" onclick="new Image().src='/logo.png?x=1'">Logo</button>
<div id="out">idle</div></body></html>`

func ajaxServer(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, ajaxPage)
	})
	mux.HandleFunc("/api/orders", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"pending":3,"total":4280,"id":"`+r.URL.Query().Get("id")+`"}`)
	})
	mux.HandleFunc("/api/login", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Set-Cookie", "sid=abc123; Path=/")
		fmt.Fprintf(w, `{"ok":true,"saw":%d}`, len(body))
	})
	mux.HandleFunc("/logo.png", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("\x89PNG\r\n\x1a\n"))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

// With a real browser: clear, click, see exactly what the click sent and what came back.
func TestTheAgentCanSeeWhichInterfaceAClickCallsAndWhatItReturns(t *testing.T) {
	c := newTestController(t)
	srv := ajaxServer(t)
	ctx := opCtx(t)
	out, err := c.Open(ctx, srv.URL+"/")
	if err != nil {
		t.Fatal(err)
	}

	r, err := c.Network(ctx, NetworkQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Requests) == 0 || r.Requests[0].Type != "Document" || r.Requests[0].Status != 200 {
		t.Fatalf("the page load itself was not recorded: %+v", r.Requests)
	}
	if _, err := c.Network(ctx, NetworkQuery{Clear: true}); err != nil {
		t.Fatal(err)
	}

	if _, err := c.Click(ctx, refOf(t, out.Snapshot, `button "Load orders"`), "Load orders"); err != nil {
		t.Fatal(err)
	}
	r, err = c.Network(ctx, NetworkQuery{Filter: "/api/"})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Requests) != 1 || r.Requests[0].Method != "GET" || !strings.Contains(r.Requests[0].URL, "/api/orders?id=7") || r.Requests[0].Status != 200 {
		t.Fatalf("%+v", r.Requests)
	}
	d, err := c.Network(ctx, NetworkQuery{ID: r.Requests[0].ID})
	if err != nil {
		t.Fatal(err)
	}
	if d.Detail == nil || !strings.Contains(d.Detail.Body, `"total":4280`) || d.Detail.RequestHeaders["X-Trace"] != "t1" {
		t.Fatalf("%+v", d.Detail)
	}

	// A sign-in: the body is seen, the password, the Authorization header and the cookie are not.
	if _, err := c.Click(ctx, refOf(t, out.Snapshot, `button "Sign in"`), "Sign in"); err != nil {
		t.Fatal(err)
	}
	r, err = c.Network(ctx, NetworkQuery{Filter: "POST"})
	if err != nil || len(r.Requests) != 1 {
		t.Fatalf("%v %+v", err, r)
	}
	d, err = c.Network(ctx, NetworkQuery{ID: r.Requests[0].ID})
	if err != nil {
		t.Fatal(err)
	}
	dump := fmt.Sprintf("%+v", d.Detail)
	for _, secret := range []string{"hunter2", "topsecret", "abc123"} {
		if strings.Contains(dump, secret) {
			t.Fatalf("%q leaked: %s", secret, dump)
		}
	}
	if !strings.Contains(d.Detail.PostData, `"user":"amy"`) || !strings.Contains(d.Detail.PostData, `[hidden]`) || !strings.Contains(d.Detail.Body, `"ok":true`) {
		t.Fatalf("%+v", d.Detail)
	}
	// The browser reports Set-Cookie separately from the other headers, so it is usually simply absent.
	if sc, has := d.Detail.ResponseHeaders["Set-Cookie"]; d.Detail.RequestHeaders["Authorization"] != "[hidden]" || (has && sc != "[hidden]") {
		t.Fatalf("%+v %+v", d.Detail.RequestHeaders, d.Detail.ResponseHeaders)
	}

	// Pictures are left out of the list unless asked for, and their bodies are never returned.
	if _, err := c.Click(ctx, refOf(t, out.Snapshot, `button "Logo"`), "Logo"); err != nil {
		t.Fatal(err)
	}
	if r, _ = c.Network(ctx, NetworkQuery{Filter: "logo"}); len(r.Requests) != 0 {
		t.Fatalf("an image is listed by default: %+v", r.Requests)
	}
	r, _ = c.Network(ctx, NetworkQuery{Filter: "logo", All: true})
	if len(r.Requests) != 1 {
		t.Fatalf("%+v", r)
	}
	if d, _ = c.Network(ctx, NetworkQuery{ID: r.Requests[0].ID}); d.Detail == nil || d.Detail.Body != "" || !strings.Contains(d.Detail.BodyNote, "not shown") {
		t.Fatalf("%+v", d.Detail)
	}
}
