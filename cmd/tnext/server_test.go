package main

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAuthGate(t *testing.T) {
	h := newServer(nil, "s3cret", false, nil, 8088, "").routes()
	// 无令牌
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/api/health", nil))
	if w.Code != 401 {
		t.Fatalf("want 401 got %d", w.Code)
	}
	if !strings.Contains(w.Header().Get("content-security-policy"), "default-src") {
		t.Fatal("missing csp")
	}
	// 请求头令牌
	w = httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/api/health", nil)
	r.Header.Set("x-tailremote-token", "s3cret")
	h.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatalf("header token got %d", w.Code)
	}
	// 查询令牌换取 Cookie 并跳转
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/?token=s3cret", nil))
	if w.Code != 303 {
		t.Fatalf("want redirect got %d", w.Code)
	}
	c := w.Result().Cookies()
	if len(c) != 1 || c[0].Name != "tr_token" || !c[0].HttpOnly {
		t.Fatalf("bad cookie %+v", c)
	}
	// 错误令牌
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/?token=nope", nil))
	if w.Code != 403 {
		t.Fatalf("want 403 got %d", w.Code)
	}
}

func TestNoTokenOpen(t *testing.T) {
	h := newServer(nil, "", false, nil, 8088, "").routes()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/api/health", nil))
	if w.Code != 200 {
		t.Fatalf("want 200 got %d", w.Code)
	}
	if w.Header().Get("x-frame-options") != "DENY" {
		t.Fatal("missing frame guard")
	}
}
