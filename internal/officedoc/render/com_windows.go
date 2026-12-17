package render

import (
	"bufio"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/windows/registry"
)

//go:embed export.ps1
var exportScript string

// progIDs are the COM names tried in order. WPS registers itself under both its own name and PowerPoint's, so on a
// machine with only WPS either one starts WPS.
var progIDs = []string{"PowerPoint.Application", "KWPP.Application"}

// DefaultBackends are the backends this platform has.
func DefaultBackends() []Backend { return []Backend{comBackend{}} }

type comBackend struct{}

func (comBackend) Name() string { return "com" }

func (comBackend) Available() bool {
	if shell() == "" {
		return false
	}
	for _, id := range progIDs {
		if k, err := registry.OpenKey(registry.CLASSES_ROOT, id+`\CLSID`, registry.QUERY_VALUE); err == nil {
			k.Close()
			return true
		}
	}
	return false
}

// shell is the PowerShell to run the script with: 7+ when present, else the one every Windows has.
func shell() string {
	for _, n := range []string{"pwsh", "powershell"} {
		if p, err := exec.LookPath(n); err == nil {
			return p
		}
	}
	return ""
}

type scriptEvent struct {
	Event   string `json:"event"`
	Kind    string `json:"kind"`
	Message string `json:"message"`
	Pids    string `json:"pids"`
	Program string `json:"program"`
	Slides  int    `json:"slides"`
}

func (b comBackend) Render(ctx context.Context, src, outDir string, slides []int, width int) (Output, error) {
	nums := make([]string, len(slides))
	for i, n := range slides {
		nums[i] = strconv.Itoa(n)
	}
	out, failed, err := runScript(ctx, "OFFICEDOC_MODE=png", "OFFICEDOC_SRC="+src, "OFFICEDOC_OUT="+outDir,
		"OFFICEDOC_WIDTH="+strconv.Itoa(width), "OFFICEDOC_SLIDES="+strings.Join(nums, ","))
	if err != nil {
		return Output{}, err
	}
	if failed != nil {
		return Output{}, scriptFailure(failed)
	}
	return out, nil
}

// ExportPDF saves a copy of the deck as PDF with the presentation program's own exporter. The script tries
// SaveCopyAs and then SaveAs with the PDF format code; a program that refuses both has no PDF export.
func (b comBackend) ExportPDF(ctx context.Context, src, dst string) (Output, error) {
	out, failed, err := runScript(ctx, "OFFICEDOC_MODE=pdf", "OFFICEDOC_SRC="+src, "OFFICEDOC_PDF="+dst)
	if err != nil {
		return Output{}, err
	}
	if failed != nil && failed.Kind == "unsupported" {
		return Output{}, fmt.Errorf("%w: %s", ErrPDFUnsupported, oneLine(failed.Message))
	}
	if failed != nil {
		return Output{}, scriptFailure(failed)
	}
	return out, nil
}

func scriptFailure(failed *scriptEvent) error {
	if failed.Kind == "unavailable" {
		return fmt.Errorf("%w: %s", ErrUnavailable, oneLine(failed.Message))
	}
	return fmt.Errorf("the presentation program failed: %s", oneLine(failed.Message))
}

// runScript runs export.ps1 with the given environment. failed is the script's own error report (nil when it
// finished); err is everything else: the process did not start, was cancelled, or ended without saying anything.
func runScript(ctx context.Context, env ...string) (out Output, failed *scriptEvent, err error) {
	script, err := os.CreateTemp("", "officedoc-render-*.ps1")
	if err != nil {
		return Output{}, nil, err
	}
	defer os.Remove(script.Name())
	if _, err := script.WriteString(exportScript); err != nil {
		script.Close()
		return Output{}, nil, err
	}
	script.Close()

	cmd := exec.CommandContext(ctx, shell(), "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", script.Name())
	cmd.Env = append(append(os.Environ(), env...), "OFFICEDOC_PROGIDS="+strings.Join(progIDs, ","))
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return Output{}, nil, err
	}
	if err := cmd.Start(); err != nil {
		return Output{}, nil, err
	}

	var started, done *scriptEvent
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		var ev scriptEvent
		if json.Unmarshal([]byte(strings.TrimSpace(sc.Text())), &ev) != nil {
			continue
		}
		switch ev.Event {
		case "started":
			started = &ev
		case "done":
			done = &ev
		case "error":
			failed = &ev
		}
	}
	waitErr := cmd.Wait()

	// A program the script started is ours to stop when the call was cancelled or ran out of time: the script's own
	// cleanup does not run when its process is killed.
	if ctx.Err() != nil && started != nil {
		killPids(started.Pids)
	}
	switch {
	case ctx.Err() != nil:
		return Output{}, nil, fmt.Errorf("rendering stopped: %w", ctx.Err())
	case failed != nil:
		return Output{}, failed, nil
	case done == nil:
		return Output{}, nil, errors.Join(errors.New("the export script ended without a result"), waitErr)
	}
	out = Output{Slides: done.Slides}
	if started != nil {
		out.Program = started.Program
	}
	return out, nil, nil
}
func killPids(list string) {
	for _, s := range strings.Split(list, ",") {
		if pid, err := strconv.Atoi(strings.TrimSpace(s)); err == nil && pid > 0 {
			kill := exec.Command("taskkill", "/PID", strconv.Itoa(pid), "/T", "/F")
			kill.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
			_ = kill.Run()
		}
	}
}

func oneLine(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 300 {
		s = s[:300] + "..."
	}
	return s
}
