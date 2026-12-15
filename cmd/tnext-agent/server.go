package main

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"runtime"
	"strings"
	"time"
)

type agentServer struct {
	token    string
	dryRun   bool
	hostname string
}

func jsonOut(w http.ResponseWriter, code int, v any) {
	w.Header().Set("content-type", "application/json; charset=utf-8")
	w.Header().Set("cache-control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *agentServer) authed(r *http.Request) bool {
	h := r.Header.Get("authorization")
	if !strings.HasPrefix(h, "Bearer ") {
		return false
	}
	got := strings.TrimPrefix(h, "Bearer ")
	return subtle.ConstantTimeCompare([]byte(got), []byte(s.token)) == 1
}

func (s *agentServer) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		jsonOut(w, 200, map[string]any{"ok": true, "agent": "tnext-agent", "version": agentVersion, "hostname": s.hostname, "os": runtime.GOOS, "dryRun": s.dryRun, "time": time.Now().Format(time.RFC3339)})
	})
	mux.HandleFunc("/power", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			jsonOut(w, 405, map[string]any{"error": "方法不允许"})
			return
		}
		if !s.authed(r) {
			jsonOut(w, 401, map[string]any{"error": "令牌无效"})
			return
		}
		var b struct {
			Action string `json:"action"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&b); err != nil {
			jsonOut(w, 422, map[string]any{"error": "JSON 无效"})
			return
		}
		if !validAction(b.Action) {
			jsonOut(w, 422, map[string]any{"error": "只支持 shutdown / reboot / sleep"})
			return
		}
		if s.dryRun {
			log.Printf("dry-run: 收到电源动作 %s", b.Action)
			jsonOut(w, 200, map[string]any{"ok": true, "scheduled": false, "dryRun": true, "action": b.Action})
			return
		}
		action := b.Action
		go func() {
			time.Sleep(700 * time.Millisecond)
			out, err := runPower(context.Background(), action)
			if err != nil {
				log.Printf("power %s 执行失败：%v %s", action, err, out)
				return
			}
			log.Printf("power %s 已执行 %s", action, out)
		}()
		jsonOut(w, 200, map[string]any{"ok": true, "scheduled": true, "action": action})
	})
	return mux
}
