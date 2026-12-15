//go:build web

// Command mate-web runs Mate without a native window: it serves the UI on a
// loopback port and opens it in the system browser. It needs no WebView2, and
// it is how the UI is checked against the real engine from a browser. Build it
// with -tags web, which also leaves the Wails runtime out of the binary.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"agentgo/internal/bridge"
	"agentgo/internal/hostui"
	"agentgo/internal/webshell"
	"agentgo/products/mate"
)

// Not the stock agentgo-web port (8788), so both can run side by side.
const defaultAddr = "127.0.0.1:8789"

func main() {
	addr := flag.String("addr", defaultAddr, "loopback address to listen on; a free port is used if it is taken by something else")
	noBrowser := flag.Bool("no-browser", false, "do not open a browser window")
	flag.Parse()

	cfg, err := mate.Load()
	if err != nil {
		log.Fatalf("product config: %v", err)
	}
	bridge.SetDataDir(cfg.DataDir())

	token, err := webshell.LoadOrCreateToken(bridge.DefaultDataDir())
	if err != nil {
		log.Fatalf("access token: %v", err)
	}

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		if webshell.IsRunning(*addr) {
			fmt.Println(cfg.ProductName, "已在运行:", *addr)
			if !*noBrowser {
				openBrowser("http://" + *addr + "/?t=" + token)
			}
			return
		}
		if ln, err = net.Listen("tcp", "127.0.0.1:0"); err != nil {
			log.Fatalf("listen: %v", err)
		}
	}

	rt, err := bridge.NewRuntime()
	if err != nil {
		log.Fatal(err)
	}
	defer rt.Close()

	svc := bridge.NewAppService(rt)
	srv := webshell.New(webshell.Options{
		Service:        svc,
		Assets:         mate.Assets(),
		AttachmentsDir: filepath.Join(rt.DataDir(), "attachments"),
		Token:          token,
	})
	bridge.AddEventSink(srv.Publish)
	svc.StartWebEvents()

	pageURL := webshell.PageURL(ln.Addr(), token)
	fmt.Println(cfg.ProductName, "已启动:", "http://"+ln.Addr().String()+"/")
	fmt.Println("数据目录:", rt.DataDir())
	fmt.Println("关闭本窗口即退出。")
	if *noBrowser {
		fmt.Println("在浏览器中打开:", pageURL)
	} else {
		openBrowser(pageURL)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		_ = ln.Close()
	}()
	if err := srv.Serve(ln); err != nil {
		log.Printf("serve: %v", err)
	}
}

func openBrowser(pageURL string) {
	b, err := hostui.OpenURL(pageURL)
	if err != nil {
		fmt.Println("无法自动打开浏览器，请手动打开:", pageURL, "(", err, ")")
		return
	}
	fmt.Println("已用", b.Name, "打开")
}
