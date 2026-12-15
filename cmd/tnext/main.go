package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"tailscale.com/client/local"
	"tailscale.com/tsnet"
)

var (
	addr         = flag.String("addr", "127.0.0.1:3290", "本地控制台监听地址")
	stateDir     = flag.String("state", "data/tsnet", "tsnet 状态目录")
	hostname     = flag.String("hostname", "tnext", "加入 tailnet 时的设备名")
	useTSNet     = flag.Bool("tsnet", false, "以独立节点加入 tailnet（需要 TS_AUTHKEY 或已有状态）")
	storeFile    = flag.String("store", "data/state.json", "备注/MAC/收藏的保存文件")
	controlURL   = flag.String("control-url", "", "可选的协调服务器（Headscale 兼容地址），留空用 Tailscale 官方")
	token        = flag.String("token", "", "暴露到 tailnet 时的访问令牌，留空表示信任 tailnet")
	secureCookie = flag.Bool("secure-cookie", false, "通过 HTTPS 反代访问时给令牌 Cookie 加 Secure")
	filesFlag    = flag.String("files", "", "只读文件根目录，多个用逗号分隔；留空禁用文件浏览")
	agentPort    = flag.Int("agent-port", 8088, "目标机 tnext-agent 的 HTTP 端口")
	agentToken   = flag.String("agent-token", os.Getenv("TNEXT_AGENT_TOKEN"), "目标机 tnext-agent 的共享令牌；也可用环境变量 TNEXT_AGENT_TOKEN")
	verFlag      = flag.Bool("version", false, "打印版本")
)

const appVersion = "1.1.0"

func main() {
	flag.Parse()
	fileRoots, err := parseFileRoots(*filesFlag)
	if err != nil {
		log.Fatalf("文件根目录无效：%v", err)
	}
	if *verFlag {
		fmt.Printf("Tailscale Ext %s (upstream v1.106.5, commit 9427c4b)\n", appVersion)
		return
	}
	if err := initStore(*storeFile); err != nil {
		log.Fatalf("初始化存储失败：%v", err)
	}

	if err := os.MkdirAll(filepath.Dir(*stateDir), 0o755); err != nil && filepath.Dir(*stateDir) != "." {
		log.Printf("创建状态目录失败：%v", err)
	}

	mode := "local"
	if *useTSNet || os.Getenv("TS_AUTHKEY") != "" {
		mode = "tsnet"
	}

	var src *Source
	var ln net.Listener
	var ts *tsnet.Server

	if mode == "tsnet" {
		log.Printf("启动 tsnet 节点 hostname=%q dir=%q", *hostname, *stateDir)
		ts = &tsnet.Server{Hostname: *hostname, Dir: *stateDir, ControlURL: *controlURL, Logf: func(f string, a ...any) { log.Printf("[tsnet] "+f, a...) }}
		defer ts.Close()
		lc, e := ts.LocalClient()
		if e != nil {
			log.Fatalf("启动 tsnet 失败：%v", e)
		}
		src = newTSNetSource(ts, lc)
		// 登录完成后再开放 tailnet 上的 80 端口；本地控制台先跑起来，便于看 AuthURL。
		go func() {
			l, e := ts.Listen("tcp", ":80")
			if e != nil {
				log.Printf("tailnet 监听失败：%v", e)
				return
			}
			log.Printf("tailnet 控制台已开放：http://%s/（分配 IP 见 /api/overview）", *hostname)
			if e := http.Serve(l, newServer(src, *token, *secureCookie, fileRoots, *agentPort, *agentToken).routes()); e != nil {
				log.Printf("tailnet serve: %v", e)
			}
		}()
	} else {
		lc := &local.Client{}
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		st, e := lc.Status(ctx)
		cancel()
		if e != nil {
			log.Printf("未连接到本机 tailscaled：%v", e)
			log.Printf("请先安装并登录 Tailscale，或用 -tsnet 加 TS_AUTHKEY 让本程序作为独立节点加入。")
		} else {
			log.Printf("已连接本机 Tailscale：backend=%s self=%s", st.BackendState, st.Self.HostName)
		}
		src = newLocalSource()
	}

	handler := newServer(src, *token, *secureCookie, fileRoots, *agentPort, *agentToken).routes()
	ln, err = net.Listen("tcp", *addr)
	if err != nil {
		log.Fatalf("监听 %s 失败：%v", *addr, err)
	}
	log.Printf("Tailscale Ext %s 本地控制台：http://%s/", appVersion, *addr)
	if *agentToken == "" {
		log.Printf("未配置 -agent-token：远程关机/重启/睡眠不可用（目标机需运行 tnext-agent）")
	}
	log.Printf("模式：%s；远程桌面通过 tailnet 直连，不需要公网端口。", mode)

	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		if e := srv.Serve(ln); e != nil && e != http.ErrServerClosed {
			log.Printf("serve: %v", e)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop
	log.Printf("正在退出…")
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = srv.Shutdown(ctx)
}

// parseFileRoots 校验并解析只读文件根目录；必须是已存在的目录，统一成绝对路径。
func parseFileRoots(raw string) ([]string, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		abs, err := filepath.Abs(p)
		if err != nil {
			return nil, err
		}
		real, err := filepath.EvalSymlinks(abs)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", p, err)
		}
		info, err := os.Stat(real)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", p, err)
		}
		if !info.IsDir() {
			return nil, fmt.Errorf("%s 不是目录", p)
		}
		out = append(out, real)
	}
	return out, nil
}
