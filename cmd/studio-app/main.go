// studio-app is the short-drama studio as a standalone program with its own review UI.
//
//	studio-app [-root DIR] [-addr 127.0.0.1:17920]
//
// It reuses AgentGo's workflow engine as a library (pause for a human, checkpoint, resume) and is described to
// AgentGo by agentgo-app.json next to this file, so AgentGo's agents can call the same HTTP endpoints.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"time"

	"agentgo/internal/studio"
)

func main() {
	root := flag.String("root", studio.DefaultRoot, "studio data directory")
	addr := flag.String("addr", "127.0.0.1:17920", "listen address (keep it on loopback: the API can spend money)")
	flag.Parse()
	if err := run(*root, *addr); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run(root, addr string) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return err
	}
	if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return fmt.Errorf("refusing to listen on %q: the API can spend money and move files, use a loopback address", addr)
	}
	cfg, err := studio.LoadConfig(root)
	if err != nil {
		return err
	}
	muse, err := studio.NewMuseClient(cfg)
	if err != nil {
		return err
	}
	h, err := studio.OpenHost(studio.Deps{Cfg: cfg, Provider: muse, Vision: muse, Logf: log.Printf})
	if err != nil {
		return err
	}
	defer h.Close()
	if n := h.MarkStale(); n > 0 {
		log.Printf("%d run(s) were interrupted by the last shutdown; they are marked interrupted", n)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	srv := &http.Server{Addr: addr, Handler: studio.NewServer(ctx, h).Handler(), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(sctx)
	}()
	log.Printf("studio-app on http://%s  (data: %s)", strings.TrimPrefix(addr, "http://"), cfg.Root)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
