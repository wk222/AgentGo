// studio-slice runs the one-shot "first frame -> muse video -> QC -> human approval -> library" workflow.
//
//	studio-slice [-root DIR] run    <run-id> <ticket.json>
//	studio-slice [-root DIR] resume <run-id> <approve | reject:reason>
//	studio-slice [-root DIR] status <run-id>
//
// Each call is its own process, so a pause at the approval step really crosses a process exit.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"

	"agentgo/internal/studio"
)

func main() {
	root := flag.String("root", studio.DefaultRoot, "studio data directory")
	flag.Parse()
	args := flag.Args()
	if len(args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: studio-slice [-root DIR] run <run-id> <ticket.json> | resume <run-id> <answer> | status <run-id>")
		os.Exit(2)
	}
	if err := run(*root, args); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run(root string, args []string) error {
	cfg, err := studio.LoadConfig(root)
	if err != nil {
		return err
	}
	muse, err := studio.NewMuseClient(cfg)
	if err != nil {
		return err
	}
	logf := func(f string, a ...any) { fmt.Fprintf(os.Stderr, f+"\n", a...) }
	h, err := studio.OpenHost(studio.Deps{Cfg: cfg, Provider: muse, Vision: muse, Logf: logf})
	if err != nil {
		return err
	}
	defer h.Close()

	// Ctrl+C stops waiting, not the job: the job is saved on disk and a later run picks it up.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	var st studio.RunState
	switch args[0] {
	case "run":
		if len(args) != 3 {
			return fmt.Errorf("run needs <run-id> <ticket.json>")
		}
		ticket, rerr := os.ReadFile(args[2])
		if rerr != nil {
			return rerr
		}
		st, err = h.Run(ctx, args[1], string(ticket))
	case "resume":
		if len(args) != 3 {
			return fmt.Errorf("resume needs <run-id> <answer>")
		}
		st, err = h.Resume(ctx, args[1], args[2])
	case "status":
		st, err = h.LoadRun(args[1])
	default:
		return fmt.Errorf("unknown command %q", args[0])
	}
	if err != nil {
		return err
	}
	b, _ := json.MarshalIndent(st, "", "  ")
	fmt.Println(string(b))
	return nil
}
