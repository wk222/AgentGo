package apps

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// answeringAs is a program on a port that says who it is at its health URL.
func answeringAs(t *testing.T, body string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// The program that answers is another app's: it is not adopted, and nothing is started over it. Two apps given
// the same port used to end up as one, with every call going to the wrong program.
func TestAnotherAppAnsweringAtTheAddressIsNotAdopted(t *testing.T) {
	req, _ := helperRequest(t, "serve")
	other := answeringAs(t, `{"ok":true,"app":"todo-inbox","version":"0.1.0","dir":"/somewhere/else"}`)
	req.Name, req.BaseURL = "mock-messenger", other.URL

	out, err := NewSupervisor().Start(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if out.State != "occupied" || out.PID != 0 {
		t.Fatalf("outcome = %+v, want occupied with nothing started", out)
	}
	if !strings.Contains(out.Occupant, "todo-inbox") {
		t.Errorf("the outcome should say whose program holds the port: %q", out.Occupant)
	}
}

// The same name in another folder is another app (two workspaces, or a copy somebody made).
func TestTheSameNameInAnotherFolderIsNotAdopted(t *testing.T) {
	req, _ := helperRequest(t, "serve")
	other := answeringAs(t, `{"ok":true,"app":"helper","dir":`+quote(t.TempDir())+`}`)
	req.BaseURL = other.URL

	out, err := NewSupervisor().Start(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if out.State != "occupied" {
		t.Fatalf("outcome = %+v, want occupied", out)
	}
}

// What is answering is this app, still running from an earlier session: it is used as it is.
func TestTheAppItselfStillAnsweringIsAdopted(t *testing.T) {
	req, _ := helperRequest(t, "serve")
	// The folder is spelled with a trailing separator and a dot, as another program may spell it.
	spelled := filepath.Join(req.Start.Dir, ".") + string(os.PathSeparator)
	own := answeringAs(t, `{"ok":true,"app":"HELPER","dir":`+quote(spelled)+`}`)
	req.BaseURL = own.URL

	out, err := NewSupervisor().Start(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if out.State != "adopted" || out.PID != 0 {
		t.Fatalf("outcome = %+v, want adopted", out)
	}
}

// A program that does not say who it is cannot be shown to be somebody else's, so it is taken at its word, as
// before.
func TestAnAnswerThatNamesNobodyIsTakenAtItsWord(t *testing.T) {
	req, _ := helperRequest(t, "serve")
	req.BaseURL = answeringAs(t, `{"ok":true}`).URL

	out, err := NewSupervisor().Start(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if out.State != "adopted" {
		t.Fatalf("outcome = %+v, want adopted", out)
	}
}

// Something that accepts connections but does not answer the health check is not this app either: this app
// answers its own health URL. Starting over it would fail to bind.
func TestAListenerThatDoesNotAnswerTheHealthCheckHoldsTheAddress(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			_ = c.Close() // not HTTP: the connection is accepted and dropped
		}
	}()
	req, _ := helperRequest(t, "serve")
	req.BaseURL = "http://" + l.Addr().String()

	out, err := NewSupervisor().Start(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if out.State != "occupied" || !strings.Contains(out.Occupant, "does not answer the health check") {
		t.Fatalf("outcome = %+v, want occupied by a program that does not answer", out)
	}
}

// The port was free when the start began and another app took it before ours bound it. The other program
// answering the health check is not ours being ready: reporting "started" there is the same wrong adoption,
// reached by another road. The start fails, and says whose program it was and what to do.
func TestAnotherProgramTakingThePortWhileWeStartIsNotOursBeingReady(t *testing.T) {
	req, port := helperRequest(t, "silent") // starts, and never binds
	req.Ready = 2 * time.Second

	serving := make(chan *http.Server, 1)
	go func() {
		time.Sleep(300 * time.Millisecond) // after the supervisor's first look found the port free
		l, err := net.Listen("tcp", "127.0.0.1:"+port)
		if err != nil {
			serving <- nil
			return
		}
		srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"ok":true,"app":"todo-inbox","dir":"/somewhere/else"}`))
		})}
		go func() { _ = srv.Serve(l) }()
		serving <- srv
	}()
	t.Cleanup(func() {
		if srv := <-serving; srv != nil {
			_ = srv.Close()
		}
	})
	sup := NewSupervisor()
	t.Cleanup(sup.StopAll)

	out, err := sup.Start(context.Background(), req)
	if err == nil {
		t.Fatalf("a foreign program answering was taken for ours being ready: %+v", out)
	}
	if !strings.Contains(err.Error(), "todo-inbox") || !strings.Contains(err.Error(), "start it again") {
		t.Errorf("the error should name the program that took the port and say what to do:\n%v", err)
	}
	if sup.Status("helper").Running {
		t.Error("the program that could not come up was left running")
	}
}

func TestWhoIsForeign(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct {
		name string
		who  answerer
		want bool
	}{
		{"nobody", answerer{}, false},
		{"unnamed answer", answerer{Up: true}, false},
		{"same app, same folder", answerer{Up: true, App: "mine", Dir: dir}, false},
		{"same name in other case", answerer{Up: true, App: "MINE"}, false},
		{"other app", answerer{Up: true, App: "theirs"}, true},
		{"same app, other folder", answerer{Up: true, App: "mine", Dir: t.TempDir()}, true},
		{"a folder that does not exist is not this one", answerer{Up: true, Dir: filepath.Join(dir, "nope")}, true},
		{"listening, no answer", answerer{Listening: true}, true},
	} {
		if got := tc.who.foreignTo("mine", dir); got != tc.want {
			t.Errorf("%s: foreignTo = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func quote(s string) string {
	// JSON string of a path: the backslashes of a Windows path have to be doubled.
	return `"` + strings.ReplaceAll(s, `\`, `\\`) + `"`
}
