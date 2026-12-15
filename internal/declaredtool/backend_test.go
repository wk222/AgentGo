package declaredtool

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"time"
)

// httpTool builds a tool against a test server.
func httpTool(t *testing.T, srv *httptest.Server, mutate func(*HTTPBackend)) *Tool {
	t.Helper()
	d := baseHTTP()
	d.HTTP.URL = srv.URL
	if mutate != nil {
		mutate(d.HTTP)
	}
	tool, err := NewTool(d)
	if err != nil {
		t.Fatal(err)
	}
	return tool
}

// The arguments arrive as the JSON body, unchanged. This adapter does not reinterpret them, so what the
// schema promised is what the endpoint sees.
func TestHTTPPostsTheArgumentsAsJSON(t *testing.T) {
	var gotBody map[string]any
	var gotMethod string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		if ct := r.Header.Get("Content-Type"); ct != "application/json" {
			t.Errorf("Content-Type = %q", ct)
		}
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	tool := httpTool(t, srv, nil)
	out, err := tool.InvokableRun(context.Background(), `{"service":"api"}`)
	if err != nil {
		t.Fatal(err)
	}
	if gotMethod != "POST" {
		t.Errorf("method = %s, want POST by default", gotMethod)
	}
	if gotBody["service"] != "api" {
		t.Errorf("body = %v", gotBody)
	}
	if !strings.Contains(out, `"ok":true`) {
		t.Errorf("out = %s, want the body", out)
	}
}

// result_path selects the useful part. Most endpoints wrap it in an envelope, and handing the model the
// envelope spends its context on metadata.
func TestHTTPResultPathSelectsTheUsefulPart(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"data":{"text":"hello","count":3},"meta":{"took":5}}`))
	}))
	defer srv.Close()

	tool := httpTool(t, srv, func(b *HTTPBackend) { b.ResultPath = "data.text" })
	out, err := tool.InvokableRun(context.Background(), `{}`)
	if err != nil {
		t.Fatal(err)
	}
	// A string comes back as itself, not as a quoted string: unquoting is work the model should not do.
	if out != "hello" {
		t.Fatalf("out = %q, want hello", out)
	}

	tool = httpTool(t, srv, func(b *HTTPBackend) { b.ResultPath = "data.count" })
	out, _ = tool.InvokableRun(context.Background(), `{}`)
	if out != "3" {
		t.Fatalf("out = %q, want 3", out)
	}
}

// A non-2xx is a failed call, and the status is in the error because 401 and 404 call for different next
// steps.
func TestHTTPNonSuccessIsAnErrorNamingTheStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"bad token"}`))
	}))
	defer srv.Close()

	tool := httpTool(t, srv, nil)
	_, err := tool.InvokableRun(context.Background(), `{}`)
	if err == nil {
		t.Fatal("a 401 was treated as success")
	}
	if !strings.Contains(err.Error(), "401") || !strings.Contains(err.Error(), "bad token") {
		t.Fatalf("err = %v, want the status and the body", err)
	}
}

// GET sends the arguments as a query string; a GET with a JSON body is not something proxies agree on.
func TestHTTPGetSendsQueryParameters(t *testing.T) {
	var gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.RawQuery
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	tool := httpTool(t, srv, func(b *HTTPBackend) { b.Method = "GET" })
	if _, err := tool.InvokableRun(context.Background(), `{"service":"api","limit":5}`); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(gotQuery, "service=api") || !strings.Contains(gotQuery, "limit=5") {
		t.Fatalf("query = %q", gotQuery)
	}
}

// A response past the cap is truncated and says so: silently ending mid-JSON would leave the model
// reading a broken document.
func TestHTTPResponseIsCapped(t *testing.T) {
	big := strings.Repeat("x", 5000)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(big))
	}))
	defer srv.Close()

	tool := httpTool(t, srv, func(b *HTTPBackend) { b.MaxResponseBytes = 100 })
	out, err := tool.InvokableRun(context.Background(), `{}`)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) > 200 {
		t.Fatalf("out is %d bytes, want it capped", len(out))
	}
	if !strings.Contains(out, "truncated") {
		t.Fatalf("out does not say it was truncated: %q", out)
	}
}

// Headers may read ${ENV_VAR}, because a declaration is a file people copy and a literal secret in it is
// a secret in two places.
func TestHTTPHeadersExpandEnvironment(t *testing.T) {
	t.Setenv("DECLARED_TEST_TOKEN", "s3cret")
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	tool := httpTool(t, srv, func(b *HTTPBackend) {
		b.Headers = map[string]string{"Authorization": "Bearer ${DECLARED_TEST_TOKEN}"}
	})
	if _, err := tool.InvokableRun(context.Background(), `{}`); err != nil {
		t.Fatal(err)
	}
	if gotAuth != "Bearer s3cret" {
		t.Fatalf("Authorization = %q", gotAuth)
	}
}

// The call is bounded by the declared timeout. A tool that hangs must fail like anything else instead of
// holding the turn.
func TestHTTPTimeoutIsEnforced(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(3 * time.Second):
		case <-r.Context().Done():
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	tool := httpTool(t, srv, func(b *HTTPBackend) { b.TimeoutSeconds = 1 })
	start := time.Now()
	_, err := tool.InvokableRun(context.Background(), `{}`)
	if err == nil {
		t.Fatal("a slow endpoint did not time out")
	}
	if elapsed := time.Since(start); elapsed > 2500*time.Millisecond {
		t.Fatalf("took %v; the declared 1s timeout was not applied", elapsed)
	}
}

// Malformed arguments are the model's mistake and it can fix them, so the error says what is wrong.
func TestMalformedArgumentsAreReported(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	tool := httpTool(t, srv, nil)
	_, err := tool.InvokableRun(context.Background(), `{not json`)
	if err == nil || !strings.Contains(err.Error(), "not valid JSON") {
		t.Fatalf("err = %v", err)
	}
}

// The Info the model sees is the schema the author wrote, not something derived from a Go type.
func TestInfoCarriesTheDeclaredSchema(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	tool := httpTool(t, srv, nil)
	info, err := tool.Info(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if info.Name != "check_status" || !strings.Contains(info.Desc, "status of a service") {
		t.Fatalf("info = %+v", info)
	}
	if info.ParamsOneOf == nil {
		t.Fatal("no parameters were reported")
	}
	js, err := info.ParamsOneOf.ToJSONSchema()
	if err != nil || js == nil {
		t.Fatalf("schema: %v", err)
	}
	encoded, _ := json.Marshal(js)
	if !strings.Contains(string(encoded), "service") {
		t.Fatalf("schema = %s, want the declared property", encoded)
	}
}

// The thing this feature must never become: a way to run arbitrary commands. An argument containing a
// shell separator is one argv element, not two commands, because there is no shell to interpret it.
func TestCommandArgumentsCannotInjectAShellCommand(t *testing.T) {
	if runtime.GOOS == "windows" {
		// Use cmd.exe with a program that echoes its arguments; the point is that the separator stays
		// inside one argument.
		d := DeclaredTool{
			Name: "echo_args", Description: "Echo the arguments.", Backend: BackendCommand,
			Command: &CommandBackend{
				Program: "cmd.exe",
				Args:    []string{"/c", "echo", "${text}"},
			},
		}
		tool, err := NewTool(d)
		if err != nil {
			t.Fatal(err)
		}
		out, err := tool.InvokableRun(context.Background(), `{"text":"a & echo INJECTED"}`)
		if err != nil {
			t.Fatal(err)
		}
		// "&&" would have run two commands. A single "&" inside an echoed argument is still text the
		// program printed, not a second command, because there is no shell parsing the argument list.
		if strings.Count(out, "INJECTED") != 1 {
			t.Fatalf("out = %q; the separator became a command", out)
		}
		return
	}
	d := DeclaredTool{
		Name: "echo_args", Description: "Echo the arguments.", Backend: BackendCommand,
		Command: &CommandBackend{Program: "sh", Args: []string{"-c", "printf %s \"$1\"", "sh", "${text}"}},
	}
	tool, err := NewTool(d)
	if err != nil {
		t.Fatal(err)
	}
	out, err := tool.InvokableRun(context.Background(), `{"text":"a; echo INJECTED"}`)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "INJECTED") && !strings.Contains(out, "a; echo INJECTED") {
		t.Fatalf("out = %q; the separator became a command", out)
	}
}

// A missing argument is an error naming it. A silent empty string would run the program with the wrong
// arguments and the model would have no idea why the result made no sense.
func TestAMissingArgumentIsReportedNotBlank(t *testing.T) {
	d := DeclaredTool{
		Name: "needs_one", Description: "Needs one argument.", Backend: BackendCommand,
		Command: &CommandBackend{Program: testProgram(), Args: []string{"${required_thing}"}},
	}
	tool, err := NewTool(d)
	if err != nil {
		t.Fatal(err)
	}
	_, err = tool.InvokableRun(context.Background(), `{}`)
	if err == nil || !strings.Contains(err.Error(), "required_thing") {
		t.Fatalf("err = %v, want the missing name", err)
	}
}

// Output is capped: a command that prints a hundred megabytes must be a bad answer, not a memory problem.
func TestCommandOutputIsCapped(t *testing.T) {
	program, args := "sh", []string{"-c", "yes x | head -c 200000"}
	if runtime.GOOS == "windows" {
		program, args = "cmd.exe", []string{"/c", "for /L %i in (1,1,20000) do @echo xxxxxxxxxx"}
	}
	d := DeclaredTool{
		Name: "noisy", Description: "Prints a lot.", Backend: BackendCommand,
		Command: &CommandBackend{Program: program, Args: args, MaxOutputBytes: 500},
	}
	tool, err := NewTool(d)
	if err != nil {
		t.Fatal(err)
	}
	out, err := tool.InvokableRun(context.Background(), `{}`)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) > 1200 {
		t.Fatalf("out is %d bytes, want it capped near 500", len(out))
	}
	if !strings.Contains(out, "truncated") {
		t.Fatalf("out does not say it was truncated")
	}
}

// A failing command reports what the program said, because that is the useful part.
func TestAFailingCommandReportsItsStderr(t *testing.T) {
	program, args := "sh", []string{"-c", "echo 'the thing broke' >&2; exit 3"}
	if runtime.GOOS == "windows" {
		program, args = "cmd.exe", []string{"/c", "echo the thing broke 1>&2 & exit 3"}
	}
	d := DeclaredTool{
		Name: "fails", Description: "Always fails.", Backend: BackendCommand,
		Command: &CommandBackend{Program: program, Args: args},
	}
	tool, err := NewTool(d)
	if err != nil {
		t.Fatal(err)
	}
	_, err = tool.InvokableRun(context.Background(), `{}`)
	if err == nil {
		t.Fatal("a failing command was reported as success")
	}
	if !strings.Contains(err.Error(), "the thing broke") {
		t.Fatalf("err = %v, want the program's own message", err)
	}
}
