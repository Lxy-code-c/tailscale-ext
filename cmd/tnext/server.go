package main

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"
	"tailscale.com/net/wsconn"
)

//go:embed public
var publicFS embed.FS

type Server struct {
	source     *Source
	token      string
	secure     bool
	files      []string
	agentPort  int
	agentToken string
}

func newServer(src *Source, token string, secure bool, files []string, agentPort int, agentToken string) *Server {
	return &Server{source: src, token: token, secure: secure, files: files, agentPort: agentPort, agentToken: agentToken}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("content-type", "application/json; charset=utf-8")
	w.Header().Set("cache-control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func readJSON(r *http.Request, dst any) error {
	defer r.Body.Close()
	dec := json.NewDecoder(io.LimitReader(r.Body, 8192))
	return dec.Decode(dst)
}

func (s *Server) overview(ctx context.Context) (*Overview, error) { return s.source.snapshot(ctx) }

func (s *Server) findDevice(ctx context.Context, id string) (*Device, *Overview, error) {
	ov, err := s.overview(ctx)
	if err != nil {
		return nil, nil, err
	}
	for i := range ov.Devices {
		if ov.Devices[i].ID == id {
			return &ov.Devices[i], ov, nil
		}
	}
	return nil, ov, fmt.Errorf("设备不存在")
}

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"ok": true, "time": time.Now().Format(time.RFC3339), "engine": "tailscale.com/tsnet"})
	})
	mux.HandleFunc("/api/overview", func(w http.ResponseWriter, r *http.Request) {
		ov, err := s.overview(r.Context())
		if err != nil {
			writeJSON(w, 503, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, 200, ov)
	})
	mux.HandleFunc("/api/export", func(w http.ResponseWriter, r *http.Request) {
		ov, err := s.overview(r.Context())
		if err != nil {
			writeJSON(w, 503, map[string]any{"error": err.Error()})
			return
		}
		w.Header().Set("content-type", "application/json; charset=utf-8")
		w.Header().Set("content-disposition", fmt.Sprintf(`attachment; filename="tailremote-%d.json"`, time.Now().Unix()))
		_ = json.NewEncoder(w).Encode(ov)
	})
	mux.HandleFunc("/api/activity", func(w http.ResponseWriter, r *http.Request) {
		st := currentStore()
		acts := nonNilActivity(st.Activity)
		writeJSON(w, 200, map[string]any{"activity": acts})
	})
	mux.HandleFunc("/api/files", s.handleFiles)
	mux.HandleFunc("/api/device/", s.handleDevice)
	mux.HandleFunc("/ws/vnc/", s.handleVNC)
	mux.Handle("/", s.static())

	var h http.Handler = mux
	if s.token != "" {
		h = s.auth(h)
	}
	return securityHeaders(h)
}

// auth 保护暴露在 tailnet 上的控制台。带 token 的链接首次访问后写入 HttpOnly Cookie，
// 之后前端同源请求自动携带；未配置 token 时保持本机受信任模式。
func (s *Server) auth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if c, err := r.Cookie("tr_token"); err == nil && c.Value == s.token {
			next.ServeHTTP(w, r)
			return
		}
		if r.Header.Get("x-tailremote-token") == s.token {
			next.ServeHTTP(w, r)
			return
		}
		if q := r.URL.Query().Get("token"); q != "" {
			if q != s.token {
				writeJSON(w, 403, map[string]any{"error": "token 不正确"})
				return
			}
			http.SetCookie(w, &http.Cookie{
				Name: "tr_token", Value: s.token, Path: "/", HttpOnly: true,
				SameSite: http.SameSiteStrictMode, Secure: s.secure, MaxAge: 30 * 86400,
			})
			u := *r.URL
			qv := u.Query()
			qv.Del("token")
			u.RawQuery = qv.Encode()
			http.Redirect(w, r, u.String(), http.StatusSeeOther)
			return
		}
		writeJSON(w, 401, map[string]any{"error": "需要访问令牌：请在 URL 后加 ?token=…"})
	})
}

func (s *Server) handleDevice(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/device/")
	parts := strings.Split(rest, "/")
	if len(parts) != 2 {
		writeJSON(w, 404, map[string]any{"error": "接口不存在"})
		return
	}
	id := parts[0]
	action := parts[1]
	dev, ov, err := s.findDevice(r.Context(), id)
	if err != nil {
		writeJSON(w, 404, map[string]any{"error": err.Error()})
		return
	}

	switch action {
	case "favorite":
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"error": "方法不允许"})
			return
		}
		var b struct {
			Value bool `json:"value"`
		}
		if err := readJSON(r, &b); err != nil {
			writeJSON(w, 422, map[string]any{"error": "JSON 无效"})
			return
		}
		_ = mutateStore(func(st *Store) {
			if b.Value {
				st.Favorites[id] = true
			} else {
				delete(st.Favorites, id)
			}
		})
		writeJSON(w, 200, map[string]any{"ok": true, "favorite": b.Value})
	case "notes":
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"error": "方法不允许"})
			return
		}
		var b struct {
			Text string `json:"text"`
		}
		if err := readJSON(r, &b); err != nil || len(b.Text) > 500 {
			writeJSON(w, 422, map[string]any{"error": "备注需为 500 字以内文本"})
			return
		}
		_ = mutateStore(func(st *Store) {
			if strings.TrimSpace(b.Text) != "" {
				st.Notes[id] = strings.TrimSpace(b.Text)
			} else {
				delete(st.Notes, id)
			}
		})
		addActivity("note", dev.Name, "更新备注")
		writeJSON(w, 200, map[string]any{"ok": true, "note": strings.TrimSpace(b.Text)})
	case "mac":
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"error": "方法不允许"})
			return
		}
		var b struct {
			MAC string `json:"mac"`
		}
		if err := readJSON(r, &b); err != nil {
			writeJSON(w, 422, map[string]any{"error": "JSON 无效"})
			return
		}
		mac := strings.TrimSpace(b.MAC)
		if mac != "" {
			if _, err := magicPacket(mac); err != nil {
				writeJSON(w, 422, map[string]any{"error": err.Error()})
				return
			}
		}
		_ = mutateStore(func(st *Store) {
			if mac != "" {
				st.MACs[id] = mac
			} else {
				delete(st.MACs, id)
			}
		})
		writeJSON(w, 200, map[string]any{"ok": true, "mac": mac})
	case "probe":
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"error": "方法不允许"})
			return
		}
		var b struct {
			Ports []int `json:"ports"`
		}
		if err := readJSON(r, &b); err != nil {
			writeJSON(w, 422, map[string]any{"error": "JSON 无效"})
			return
		}
		ports, err := validatePorts(b.Ports)
		if err != nil {
			writeJSON(w, 422, map[string]any{"error": err.Error()})
			return
		}
		ip := dev.IPv4
		if ip == "" {
			ip = dev.IPv6
		}
		if ip == "" {
			writeJSON(w, 422, map[string]any{"error": "设备没有 IP"})
			return
		}
		results, err := probeDevice(r.Context(), s.source.dial, ip, ports)
		if err != nil {
			writeJSON(w, 422, map[string]any{"error": err.Error()})
			return
		}
		open := 0
		for _, x := range results {
			if x["open"] == true {
				open++
			}
		}
		addActivity("probe", dev.Name, fmt.Sprintf("探测 %v，开放 %d 个", ports, open))
		writeJSON(w, 200, map[string]any{"ip": ip, "results": results})
	case "wol":
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"error": "方法不允许"})
			return
		}
		var b struct {
			MAC      string `json:"mac"`
			WaitPort int    `json:"waitPort"`
			Timeout  int    `json:"timeout"`
		}
		if err := readJSON(r, &b); err != nil {
			writeJSON(w, 422, map[string]any{"error": "JSON 无效"})
			return
		}
		mac := b.MAC
		if mac == "" {
			mac = dev.MAC
		}
		if mac == "" {
			writeJSON(w, 422, map[string]any{"error": "先填写目标设备的 MAC 地址"})
			return
		}
		if err := sendWOL(mac, dev.IPv4); err != nil {
			writeJSON(w, 500, map[string]any{"error": "魔术包发送失败：" + err.Error()})
			return
		}
		port := b.WaitPort
		if port == 0 {
			port = 3389
		}
		if _, err := validatePorts([]int{port}); err != nil {
			writeJSON(w, 422, map[string]any{"error": err.Error()})
			return
		}
		timeout := b.Timeout
		if timeout <= 0 || timeout > 120 {
			timeout = 60
		}
		wait := r.URL.Query().Get("wait") == "1"
		reachable, secs := false, 0
		if wait && dev.IPv4 != "" {
			reachable, secs = waitReachable(r.Context(), s.source.dial, dev.IPv4, port, time.Duration(timeout)*time.Second)
		}
		addActivity("wol", dev.Name, fmt.Sprintf("发送魔术包 MAC=%s，等待端口 %d：%v", maskMAC(mac), port, reachable))
		writeJSON(w, 200, map[string]any{"ok": true, "sent": true, "reachable": reachable, "waitedSeconds": secs, "port": port})
	case "power":
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"error": "方法不允许"})
			return
		}
		var b struct {
			Action string `json:"action"`
		}
		if err := readJSON(r, &b); err != nil {
			writeJSON(w, 422, map[string]any{"error": "JSON 无效"})
			return
		}
		if !validPowerAction(b.Action) {
			writeJSON(w, 422, map[string]any{"error": "只支持 shutdown / reboot / sleep"})
			return
		}
		ip := dev.IPv4
		if ip == "" {
			ip = dev.IPv6
		}
		if ip == "" {
			writeJSON(w, 422, map[string]any{"error": "设备没有 IP"})
			return
		}
		if s.agentToken == "" {
			writeJSON(w, 501, map[string]any{"error": "未配置 -agent-token，无法调用目标机 tnext-agent"})
			return
		}
		result, err := powerTarget(r.Context(), s.source.dial, ip, s.agentPort, s.agentToken, b.Action)
		if err != nil {
			addActivity("power", dev.Name, b.Action+" 失败："+err.Error())
			writeJSON(w, 502, map[string]any{"error": err.Error()})
			return
		}
		addActivity("power", dev.Name, b.Action+" 已下发")
		writeJSON(w, 200, map[string]any{"ok": true, "action": b.Action, "result": result})
	case "rdp":
		ip := dev.IPv4
		if ip == "" {
			ip = dev.IPv6
		}
		if ip == "" {
			writeJSON(w, 422, map[string]any{"error": "设备没有 IP"})
			return
		}
		port := 3389
		if p := r.URL.Query().Get("port"); p != "" {
			if n, err := strconv.Atoi(p); err == nil && n > 0 && n < 65536 {
				port = n
			}
		}
		user := strings.TrimSpace(r.URL.Query().Get("username"))
		if user == "" && dev.User.Login != "" {
			user = dev.User.Login
			if i := strings.IndexAny(user, "@"); i > 0 {
				user = user[:i]
			}
		}
		user = strings.NewReplacer("\r", "", "\n", "", ":", "").Replace(user)
		body := fmt.Sprintf("full address:s:%s:%d\r\nprompt for credentials:i:1\r\nusername:s:%s\r\nadministrative session:i:0\r\nscreen mode id:i:2\r\nauthentication level:i:2\r\n", ip, port, user)
		w.Header().Set("content-type", "application/x-rdp")
		w.Header().Set("content-disposition", fmt.Sprintf(`attachment; filename="%s.rdp"`, safeName(dev.Name)))
		_, _ = io.WriteString(w, body)
		addActivity("rdp", dev.Name, "下载 RDP 连接文件")
		_ = ov
	default:
		writeJSON(w, 404, map[string]any{"error": "接口不存在"})
	}
}

func (s *Server) handleVNC(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/ws/vnc/")
	if id == "" {
		http.Error(w, "missing device", 400)
		return
	}
	port := 5900
	if p := r.URL.Query().Get("port"); p != "" {
		if n, err := strconv.Atoi(p); err == nil {
			port = n
		}
	}
	if port < 5900 || port > 5999 {
		http.Error(w, "only VNC range 5900-5999", 422)
		return
	}
	dev, _, err := s.findDevice(r.Context(), id)
	if err != nil {
		http.Error(w, "device not found", 404)
		return
	}
	ip := dev.IPv4
	if ip == "" {
		ip = dev.IPv6
	}
	if ip == "" {
		http.Error(w, "device has no IP", 422)
		return
	}
	if !isTailnetIP(ip) {
		http.Error(w, "target not in tailnet", 422)
		return
	}
	target, err := s.source.dial(r.Context(), net.JoinHostPort(ip, strconv.Itoa(port)), 5*time.Second)
	if err != nil {
		http.Error(w, "VNC connect failed: "+err.Error(), 502)
		return
	}
	defer target.Close()

	c, err := websocket.Accept(w, r, &websocket.AcceptOptions{OriginPatterns: []string{"*"}, CompressionMode: websocket.CompressionDisabled})
	if err != nil {
		log.Printf("vnc websocket: %v", err)
		return
	}
	nc := wsconn.NetConn(r.Context(), c, websocket.MessageBinary, r.RemoteAddr)
	defer nc.Close()
	done := make(chan struct{}, 2)
	go func() { _, _ = io.Copy(target, nc); done <- struct{}{} }()
	go func() { _, _ = io.Copy(nc, target); done <- struct{}{} }()
	<-done
}

func (s *Server) static() http.Handler {
	sub, err := fs.Sub(publicFS, "public")
	if err != nil {
		panic(err)
	}
	fileServer := http.FileServer(http.FS(sub))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			http.ServeFileFS(w, r, sub, "index.html")
			return
		}
		fileServer.ServeHTTP(w, r)
	})
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("x-content-type-options", "nosniff")
		w.Header().Set("x-frame-options", "DENY")
		w.Header().Set("referrer-policy", "same-origin")
		w.Header().Set("content-security-policy", "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; script-src 'self'; connect-src 'self' ws: wss:; frame-ancestors 'none'")
		next.ServeHTTP(w, r)
	})
}

func safeName(s string) string {
	repl := strings.NewReplacer("/", "_", "\\", "_", ":", "_", "*", "_", "?", "_", "\"", "_", "<", "_", ">", "_", "|", "_", " ", "_")
	out := repl.Replace(s)
	if out == "" {
		out = "device"
	}
	if len([]rune(out)) > 40 {
		out = string([]rune(out)[:40])
	}
	return out
}

func maskMAC(mac string) string {
	m := strings.NewReplacer(":", "", "-", "").Replace(mac)
	if len(m) >= 4 {
		return "**:**:**:**:" + m[len(m)-4:len(m)-2] + ":" + m[len(m)-2:]
	}
	return "**"
}
