package main

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPowerTarget(t *testing.T) {
	var gotAction, gotAuth string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("authorization")
		var b struct {
			Action string `json:"action"`
		}
		_ = json.NewDecoder(r.Body).Decode(&b)
		gotAction = b.Action
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "scheduled": true, "action": b.Action})
	}))
	defer ts.Close()
	_, portStr, _ := net.SplitHostPort(strings.TrimPrefix(ts.URL, "http://"))
	port := mustAtoi(portStr)

	dial := func(ctx context.Context, addr string, timeout time.Duration) (net.Conn, error) {
		return net.DialTimeout("tcp", "127.0.0.1:"+portStr, timeout)
	}
	out, err := powerTarget(context.Background(), dial, "100.64.1.2", port, "0123456789abcdef", "sleep")
	if err != nil {
		t.Fatal(err)
	}
	if gotAction != "sleep" || gotAuth != "Bearer 0123456789abcdef" || out["scheduled"] != true {
		t.Fatalf("action=%q auth=%q out=%v", gotAction, gotAuth, out)
	}
	if _, err := powerTarget(context.Background(), dial, "100.64.1.2", port, "0123456789abcdef", "format"); err == nil {
		t.Fatal("bad action must fail")
	}
	if _, err := powerTarget(context.Background(), dial, "8.8.8.8", port, "0123456789abcdef", "shutdown"); err == nil {
		t.Fatal("public IP must fail")
	}
}

func mustAtoi(s string) int {
	n := 0
	for _, c := range s {
		n = n*10 + int(c-'0')
	}
	return n
}
