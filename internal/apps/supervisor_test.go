package apps

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// TestHelperProcess is not a test: it is the program the supervisor tests start. The test binary runs
// itself with APPS_HELPER set, which gives a real child process without needing Python or a fixture.
func TestHelperProcess(t *testing.T) {
	mode := os.Getenv("APPS_HELPER")
	if mode == "" {
		return
	}
	switch mode {
	case "serve":
		mux := http.NewServeMux()
		mux.HandleFunc("/api/ping", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, `{"ok":true}`) })
		mux.HandleFunc("/api/env", func(w http.ResponseWriter, r *http.Request) {
			json.NewEncoder(w).Encode(map[string]string{
				"port": os.Getenv("PORT"), "name": os.Getenv("AGENTGO_APP_NAME"),
				"dir": os.Getenv("AGENTGO_APP_DIR"), "mode": os.Getenv("MODE"),
			})
		})
		fmt.Println("helper serving on", os.Getenv("PORT"))
		_ = http.ListenAndServe("127.0.0.1:"+os.Getenv("PORT"), mux)
	case "exit":
		fmt.Fprintln(os.Stderr, "boom: cannot open the database")
		os.Exit(3)
	case "silent":
		fmt.Println("started but never listens")
		// Bounded, so a supervisor that fails to kill it leaves a stray for seconds, not forever; the
		// heartbeat is how a test sees whether it is still alive.
		beat := os.Getenv("APPS_HEARTBEAT")
		for i := 0; i < 150; i++ {
			if beat != "" {
				_ = os.WriteFile(beat, []byte(time.Now().String()), 0o644)
			}
			time.Sleep(100 * time.Millisecond)
		}
	case "launcher":
		// What `py -3 server.py` does on Windows: the process that was started is only a launcher, and
		// the server that holds the port is its child.
		child := exec.Command(os.Args[0], "-test.run=TestHelperProcess")
		child.Env = append(os.Environ(), "APPS_HELPER=serve")
		child.Stdout, child.Stderr = os.Stdout, os.Stderr
		if err := child.Start(); err != nil {
			fmt.Fprintln(os.Stderr, "launcher:", err)
			os.Exit(4)
		}
		_ = child.Wait()
	}
	os.Exit(0)
}

func freePort(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	_, port, _ := net.SplitHostPort(l.Addr().String())
	return port
}

func helperRequest(t *testing.T, mode string) (StartRequest, string) {
	t.Helper()
	port := freePort(t)
	dir := t.TempDir()
	return StartRequest{
		Name:    "helper",
		BaseURL: "http://127.0.0.1:" + port,
		Health:  "/api/ping",
		Start: ProcessStart{
			Command: []string{os.Args[0], "-test.run=TestHelperProcess"},
			Dir:     dir,
			Env:     map[string]string{"APPS_HELPER": mode, "MODE": "demo"},
		},
		LogPath: dir + string(os.PathSeparator) + "logs" + string(os.PathSeparator) + "helper.log",
		Ready:   15 * time.Second,
	}, port
}

func getJSON(t *testing.T, url string) map[string]string {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]string
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

func portClosed(port string) bool {
	conn, err := net.DialTimeout("tcp", "127.0.0.1:"+port, 300*time.Millisecond)
	if err != nil {
		return true
	}
	conn.Close()
	return false
}

func waitUntil(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestStartLaunchesTheProgramAndStopEndsIt(t *testing.T) {
	sup := NewSupervisor()
	t.Cleanup(sup.StopAll)
	req, port := helperRequest(t, "serve")

	out, err := sup.Start(context.Background(), req)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if out.State != "started" || out.PID == 0 {
		t.Fatalf("outcome = %+v", out)
	}
	if !strings.Contains(out.LogTail, "helper serving on "+port) {
		t.Errorf("log tail = %q, want the program's own output", out.LogTail)
	}
	st := sup.Status("helper")
	if !st.Running || st.PID != out.PID {
		t.Fatalf("status = %+v", st)
	}

	// The program was told which port to use and who it is: that is how a generated server knows where to
	// listen without the model hard-coding a number twice.
	env := getJSON(t, req.BaseURL+"/api/env")
	if env["port"] != port || env["name"] != "helper" || env["dir"] != req.Start.Dir || env["mode"] != "demo" {
		t.Errorf("child environment = %v", env)
	}

	// A second start does not launch a second copy.
	again, err := sup.Start(context.Background(), req)
	if err != nil || again.State != "already_running" || again.PID != out.PID {
		t.Fatalf("second start = %+v, %v", again, err)
	}

	if !sup.Stop("helper") {
		t.Fatal("stop reported nothing to stop")
	}
	waitUntil(t, "the port to close", func() bool { return portClosed(port) })
	if sup.Status("helper").Running {
		t.Error("still reported running after stop")
	}
	if sup.Stop("helper") {
		t.Error("stopping twice must report there was nothing to stop")
	}
}

// A program that dies at once is reported with what it said, not as a timeout: "exited with status 3:
// cannot open the database" is something the model can fix, "nothing answered" is not.
func TestAProgramThatDiesEarlyIsReportedWithItsOutput(t *testing.T) {
	sup := NewSupervisor()
	t.Cleanup(sup.StopAll)
	req, _ := helperRequest(t, "exit")
	_, err := sup.Start(context.Background(), req)
	if err == nil {
		t.Fatal("a program that exits before answering must fail to start")
	}
	for _, want := range []string{"exited before it answered", "exit status 3", "boom: cannot open the database"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q lacks %q", err, want)
		}
	}
	if sup.Status("helper").Running {
		t.Error("a failed start must not be recorded as running")
	}
}

// A program that runs but never listens is killed when the wait ends. Leaving it would leave an orphan
// that the next start trips over.
func TestAProgramThatNeverAnswersIsKilledAndExplained(t *testing.T) {
	sup := NewSupervisor()
	t.Cleanup(sup.StopAll)
	req, port := helperRequest(t, "silent")
	req.Ready = 1500 * time.Millisecond
	beat := req.Start.Dir + string(os.PathSeparator) + "heartbeat"
	req.Start.Env["APPS_HEARTBEAT"] = beat
	began := time.Now()
	_, err := sup.Start(context.Background(), req)
	if err == nil {
		t.Fatal("a program that never listens must fail to start")
	}
	if time.Since(began) > 10*time.Second {
		t.Errorf("took %s; the wait must honour its bound", time.Since(began))
	}
	for _, want := range []string{"nothing answered", "PORT environment variable", port, "started but never listens"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q lacks %q", err, want)
		}
	}
	if sup.Status("helper").Running {
		t.Error("a program that failed to start must not be left supervised")
	}
	// Not being recorded proves nothing about the process. Its heartbeat does: a killed program stops
	// writing it, an orphan keeps going.
	time.Sleep(700 * time.Millisecond)
	first := modTime(t, beat)
	time.Sleep(500 * time.Millisecond)
	if second := modTime(t, beat); !second.Equal(first) {
		t.Error("the program is still running after the failed start; it was left behind as an orphan")
	}
}

func modTime(t *testing.T, path string) time.Time {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("heartbeat: %v (the program never ran)", err)
	}
	return info.ModTime()
}

// A started program may be only a launcher for the real server (`py -3 server.py` is). Stopping must end
// the server too, or it keeps the port and the next start finds something answering that nobody owns.
func TestStopEndsTheWholeProcessTreeNotJustTheRoot(t *testing.T) {
	sup := NewSupervisor()
	t.Cleanup(sup.StopAll)
	req, port := helperRequest(t, "launcher")
	if _, err := sup.Start(context.Background(), req); err != nil {
		t.Fatalf("start: %v", err)
	}
	if got := getJSON(t, req.BaseURL+"/api/env"); got["port"] != port {
		t.Fatalf("the launcher's child is not serving: %v", got)
	}
	sup.Stop("helper")
	waitUntil(t, "the launcher's child to release the port", func() bool { return portClosed(port) })
}

// Something already answering at the address is adopted, not started over: a second copy would fail to
// bind and its crash log would be mistaken for the healthy one's.
func TestSomethingAlreadyAnsweringIsAdoptedNotStartedAgain(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "ok") }))
	defer srv.Close()
	sup := NewSupervisor()
	req, _ := helperRequest(t, "serve")
	req.BaseURL = srv.URL
	req.Health = "/api/ping"
	out, err := sup.Start(context.Background(), req)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if out.State != "adopted" || out.PID != 0 {
		t.Fatalf("outcome = %+v, want adopted with no process started", out)
	}
	if sup.Status("helper").Running {
		t.Error("an adopted program is not this supervisor's to stop")
	}
}

func TestStartRefusesWhatCannotBeStartedHere(t *testing.T) {
	sup := NewSupervisor()
	good, _ := helperRequest(t, "serve")

	remote := good
	remote.BaseURL = "http://example.com:8080"
	noPort := good
	noPort.BaseURL = "http://127.0.0.1"
	noCommand := good
	noCommand.Start.Command = nil
	noDir := good
	noDir.Start.Dir = good.Start.Dir + string(os.PathSeparator) + "missing"
	noProgram := good
	noProgram.Start.Command = []string{"definitely-not-a-program-xyz"}

	cases := map[string]struct {
		req  StartRequest
		want string
	}{
		"remote host": {remote, "not this machine"},
		"no port":     {noPort, "no port"},
		"no command":  {noCommand, "no start command"},
		"no folder":   {noDir, "does not exist"},
		"no program":  {noProgram, "was not found"},
	}
	for name, c := range cases {
		_, err := sup.Start(context.Background(), c.req)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want it to mention %q", name, err, c.want)
		}
	}
}

func TestStopAllEndsEveryProgram(t *testing.T) {
	sup := NewSupervisor()
	var ports []string
	for _, name := range []string{"a", "b"} {
		req, port := helperRequest(t, "serve")
		req.Name = name
		if _, err := sup.Start(context.Background(), req); err != nil {
			t.Fatalf("start %s: %v", name, err)
		}
		ports = append(ports, port)
	}
	sup.StopAll()
	for _, port := range ports {
		port := port
		waitUntil(t, "port "+port+" to close", func() bool { return portClosed(port) })
	}
}

// The model writes `python`, but a machine may only have python3 (or the py launcher). That must not
// make a correct program fail to start.
func TestPythonAndPython3StandInForEachOther(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"python", "python3"} {
		path, args, err := resolveProgram(dir, []string{name, "server.py"})
		if err != nil {
			t.Skipf("no Python on this machine: %v", err)
		}
		if path == "" || len(args) == 0 || args[len(args)-1] != "server.py" {
			t.Errorf("%s resolved to %q %v", name, path, args)
		}
	}
}

func TestOnlyLoopbackAddressesAreSupervised(t *testing.T) {
	for _, ok := range []string{"http://127.0.0.1:1", "http://localhost:80", "http://[::1]:9"} {
		if _, _, err := loopbackAddress(ok); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	for _, bad := range []string{"http://0.0.0.0:1", "http://192.168.1.5:80", "http://example.com:80", "not a url", ""} {
		if _, _, err := loopbackAddress(bad); err == nil {
			t.Errorf("%q must be refused", bad)
		}
	}
}

func TestTheLogTailIsCutAtALineStart(t *testing.T) {
	path := t.TempDir() + string(os.PathSeparator) + "x.log"
	var b strings.Builder
	for i := 0; i < 400; i++ {
		fmt.Fprintf(&b, "line %03d xxxxxxxxxxxxxxxxxxxx\n", i)
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	tail := tailOf(path)
	if len(tail) > 3100 || !strings.HasPrefix(tail, "line ") || !strings.HasSuffix(tail, "line 399 xxxxxxxxxxxxxxxxxxxx") {
		t.Errorf("tail = %q ... (%d bytes)", tail[:20], len(tail))
	}
	if got := tailOf(path + ".missing"); got != "(no output)" {
		t.Errorf("missing log = %q", got)
	}
}
