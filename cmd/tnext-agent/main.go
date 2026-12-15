package main

import (
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"tailscale.com/tsnet"
)

var (
	stateDir = flag.String("state", "data/agent-state", "tsnet 状态目录")
	hostname = flag.String("hostname", "", "加入 tailnet 时的设备名，默认 <主机名>-agent")
	port     = flag.Int("port", 8088, "tailnet 内 HTTP 监听端口")
	token    = flag.String("token", os.Getenv("TNEXT_AGENT_TOKEN"), "共享令牌，至少 16 字符；也可用 TNEXT_AGENT_TOKEN")
	dryRun   = flag.Bool("dry-run", false, "只记录不执行电源动作，用于验证")
	verFlag  = flag.Bool("version", false, "打印版本")
)

const agentVersion = "1.1.0"

func main() {
	flag.Parse()
	if *verFlag {
		fmt.Printf("tnext-agent %s (upstream v1.106.5, commit 9427c4b)\n", agentVersion)
		return
	}
	if len(*token) < 16 {
		log.Fatalf("必须设置 -token 或 TNEXT_AGENT_TOKEN，且至少 16 个字符")
	}
	if *port <= 0 || *port > 65535 {
		log.Fatalf("端口无效：%d", *port)
	}
	name := strings.TrimSpace(*hostname)
	if name == "" {
		h, err := os.Hostname()
		if err != nil || strings.TrimSpace(h) == "" {
			h = "device"
		}
		name = strings.TrimSpace(h) + "-agent"
	}
	if err := os.MkdirAll(filepath.Dir(*stateDir), 0o755); err != nil && filepath.Dir(*stateDir) != "." {
		log.Printf("创建状态目录失败：%v", err)
	}

	ts := &tsnet.Server{Hostname: name, Dir: *stateDir, AuthKey: os.Getenv("TS_AUTHKEY"), Logf: func(f string, a ...any) { log.Printf("[tsnet] "+f, a...) }}
	defer ts.Close()
	ln, err := ts.Listen("tcp", fmt.Sprintf(":%d", *port))
	if err != nil {
		log.Fatalf("tsnet 监听失败：%v", err)
	}
	log.Printf("tnext-agent %s 已监听 tailnet :%d（dry-run=%v）", agentVersion, *port, *dryRun)

	h := &agentServer{token: *token, dryRun: *dryRun, hostname: name}
	srv := &http.Server{Handler: h.routes(), ReadHeaderTimeout: 5 * time.Second}
	go func() {
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			log.Printf("serve: %v", err)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop
	log.Printf("正在退出…")
	_ = srv.Close()
}
