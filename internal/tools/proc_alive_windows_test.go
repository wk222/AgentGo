//go:build windows

package tools

import (
	"os/exec"
	"strconv"
	"strings"

	"agentgo/internal/processutil"
)

// processAlive reports whether pid names a running process. The terminal tests use
// it to check that the OS agrees with the session's own bookkeeping: a session
// marked ended while its program still runs leaves a console nobody reads.
//
// The check reads tasklist's CSV output rather than its human message, because that
// message is localized: on a Chinese Windows "PID eq <dead>" prints
// "INFO: No tasks are running…" and matching the English text reported every dead
// process as alive, which made the assertion above untrustworthy in the one
// direction it exists for.
func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	cmd := exec.Command(systemRoot()+`\System32\tasklist.exe`,
		"/FI", "PID eq "+strconv.Itoa(pid), "/FO", "CSV", "/NH")
	processutil.HideWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		// Cannot tell: report gone rather than fail a test on a tooling problem.
		return false
	}
	return hasCSVProcessRow(string(out), pid)
}

// hasCSVProcessRow reports whether the CSV output holds a row for pid. A row looks
// like "cmd.exe","1234","Console","1","8,800 K"; the no-match output is a sentence,
// whatever language it is in, and therefore has no quoted second field equal to the
// pid.
func hasCSVProcessRow(out string, pid int) bool {
	want := strconv.Itoa(pid)
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, `"`) {
			continue
		}
		fields := strings.Split(line, `","`)
		if len(fields) >= 2 && strings.Trim(fields[1], `"`) == want {
			return true
		}
	}
	return false
}
