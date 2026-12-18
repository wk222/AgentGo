//go:build windows

package browsercontrol

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

const helperEnv = "BROWSERCONTROL_LIFETIME_HELPER"

// TestLifetimeHelper is not a test: it is the process the tests below start. As
// "parent" it starts a long-lived "child", binds it to its own lifetime and
// prints the child's id.
func TestLifetimeHelper(t *testing.T) {
	switch os.Getenv(helperEnv) {
	case "child":
		time.Sleep(time.Minute)
	case "parent":
		child := exec.Command(os.Args[0], "-test.run=^TestLifetimeHelper$")
		child.Env = append(os.Environ(), helperEnv+"=child")
		if err := child.Start(); err != nil {
			t.Fatal(err)
		}
		if err := bindToParentLifetime(child); err != nil {
			t.Fatal(err)
		}
		os.Stdout.WriteString(strconv.Itoa(child.Process.Pid) + "\n")
		time.Sleep(time.Minute)
	}
}

func processEnded(pid int, within time.Duration) bool {
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return true // already gone
	}
	defer windows.CloseHandle(h)
	event, _ := windows.WaitForSingleObject(h, uint32(within.Milliseconds()))
	return event == windows.WAIT_OBJECT_0
}

func TestBrowserDiesWhenTheMainProcessIsKilled(t *testing.T) {
	parent := exec.Command(os.Args[0], "-test.run=^TestLifetimeHelper$")
	parent.Env = append(os.Environ(), helperEnv+"=parent")
	out, err := parent.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := parent.Start(); err != nil {
		t.Fatal(err)
	}
	defer parent.Process.Kill()
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatalf("the helper did not report its child: %v", err)
	}
	pid, err := strconv.Atoi(line[:len(line)-1])
	if err != nil {
		t.Fatalf("child id %q: %v", line, err)
	}
	defer func() {
		if p, err := os.FindProcess(pid); err == nil {
			_ = p.Kill()
		}
	}()
	if processEnded(pid, 200*time.Millisecond) {
		t.Fatal("the child ended before its parent was killed")
	}
	if err := parent.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if !processEnded(pid, 10*time.Second) {
		t.Fatal("the child outlived its killed parent")
	}
}

// Chromium opens <profile>\lockfile without write sharing while it runs.
func TestProfileInUseFollowsTheBrowsersLockFile(t *testing.T) {
	profile := t.TempDir()
	if osProfileInUse(profile) {
		t.Fatal("an empty profile is not in use")
	}
	lock := filepath.Join(profile, "lockfile")
	name, err := windows.UTF16PtrFromString(lock)
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateFile(name, windows.GENERIC_WRITE, windows.FILE_SHARE_READ, nil,
		windows.CREATE_ALWAYS, windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_DELETE_ON_CLOSE, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !osProfileInUse(profile) {
		t.Fatal("a held lock file means the profile is in use")
	}
	_ = windows.CloseHandle(h)
	if osProfileInUse(profile) {
		t.Fatal("the profile is free once the browser let go")
	}
	if err := os.WriteFile(lock, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if osProfileInUse(profile) {
		t.Fatal("a leftover lock file nobody holds is not a running browser")
	}
}
