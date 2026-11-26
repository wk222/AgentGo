package apps

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Whose answer it is. Starting a program on a port somebody else holds either fails to bind or, worse, looks
// like it worked, because the other program answers the health check. Taking over an answer is only right when
// the answer is this app's own.
//
// It was not checked, and two apps that had been given the same port (two conversations scaffolding at the same
// moment both probe, find it free, and both declare it) ended up as one: the second "started" by adopting the
// first, and every call the agent made went to the wrong program until it read the program's reply closely enough
// to notice, which cost it most of a turn.

// answerer is what the address in front of a program says about itself.
type answerer struct {
	// Up: the health URL answered 2xx (or, with no health URL, a connection was accepted).
	Up bool
	// Listening: something accepts connections but the health URL did not answer 2xx. Whatever it is, it is
	// not this app: this app answers its own health URL.
	Listening bool
	// App and Dir are what an app built on aap_kit reports at its health URL. A program that reports neither
	// (anything else that has a health URL) cannot be told apart and is taken at its word.
	App, Dir string
}

// probeAddress asks the address who is there.
func probeAddress(ctx context.Context, healthURL, host, port string) answerer {
	var a answerer
	if healthURL == "" {
		a.Up = tcpAccepts(host, port)
		return a
	}
	rctx, cancel := context.WithTimeout(ctx, 800*time.Millisecond)
	defer cancel()
	if req, err := http.NewRequestWithContext(rctx, http.MethodGet, healthURL, nil); err == nil {
		if resp, err := http.DefaultClient.Do(req); err == nil {
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<10))
			resp.Body.Close()
			if resp.StatusCode >= 200 && resp.StatusCode < 300 {
				a.Up = true
				var who struct {
					App string `json:"app"`
					Dir string `json:"dir"`
				}
				if json.Unmarshal(body, &who) == nil {
					a.App, a.Dir = who.App, who.Dir
				}
				return a
			}
		}
	}
	a.Listening = tcpAccepts(host, port)
	return a
}

func tcpAccepts(host, port string) bool {
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(host, port), 500*time.Millisecond)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

// foreignTo reports whether the answer is somebody else's: a program that is not the app called name whose code
// is in dir. An answer that says nothing about who it is cannot be shown to be foreign.
func (a answerer) foreignTo(name, dir string) bool {
	if !a.Up {
		return a.Listening
	}
	if a.App != "" && !strings.EqualFold(strings.TrimSpace(a.App), strings.TrimSpace(name)) {
		return true
	}
	if a.Dir != "" && dir != "" && !sameFolder(a.Dir, dir) {
		return true
	}
	return false
}

// describe says who is there, for the model: it has to decide what to do about it.
func (a answerer) describe() string {
	switch {
	case a.App != "" && a.Dir != "":
		return "the app " + a.App + " (" + a.Dir + ")"
	case a.App != "":
		return "the app " + a.App
	case a.Up:
		return "a program that is not this app"
	default:
		return "a program that accepts connections but does not answer the health check"
	}
}

// lostThePort is what to tell the agent when a program it started did not come up and somebody else's program
// holds its port now: the likely reason, and what to do. It is empty when nobody foreign is there. The port was
// free when the start began, so the other program took it in between, which is exactly what two apps declared at
// the same port do.
func lostThePort(ctx context.Context, name, healthURL, host, port, dir string) string {
	who := probeAddress(ctx, healthURL, host, port)
	if !(who.Up || who.Listening) || !who.foreignTo(name, dir) {
		return ""
	}
	return " Port " + port + " is held by " + who.describe() + ", which probably took it while this program was starting: " +
		"start it again and it is moved to a free port."
}

// sameFolder reports whether two paths are the same folder. Windows spells one folder several ways (case,
// slashes, short names), and Python and Go do not spell it alike, so the folders themselves are compared when
// both exist.
func sameFolder(a, b string) bool {
	ia, errA := os.Stat(a)
	ib, errB := os.Stat(b)
	if errA == nil && errB == nil {
		return os.SameFile(ia, ib)
	}
	x, errA := filepath.Abs(a)
	y, errB := filepath.Abs(b)
	if errA != nil || errB != nil {
		return a == b
	}
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		return strings.EqualFold(x, y)
	}
	return x == y
}
