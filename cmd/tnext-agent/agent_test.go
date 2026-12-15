package main

import (
	"bytes"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestActionWhitelist(t *testing.T) {
	for _, a := range []string{"shutdown", "reboot", "sleep"} {
		if !validAction(a) {
			t.Fatalf("%s should be valid", a)
		}
	}
	for _, a := range []string{"", "rm -rf /", "hibernate", "Shutdown"} {
		if validAction(a) {
			t.Fatalf("%q should be rejected", a)
		}
	}
}

func TestPowerEndpointAuth(t *testing.T) {
	h := (&agentServer{token: "0123456789abcdef", dryRun: true, hostname: "test"}).routes()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("POST", "/power", strings.NewReader(`{"action":"sleep"}`)))
	if w.Code != 401 {
		t.Fatalf("want 401 got %d", w.Code)
	}
	req := httptest.NewRequest("POST", "/power", bytes.NewBufferString(`{"action":"sleep"}`))
	req.Header.Set("authorization", "Bearer 0123456789abcdef")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"dryRun":true`) {
		t.Fatalf("dry-run got %d %s", w.Code, w.Body.String())
	}
	req = httptest.NewRequest("POST", "/power", bytes.NewBufferString(`{"action":"format"}`))
	req.Header.Set("authorization", "Bearer 0123456789abcdef")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != 422 {
		t.Fatalf("bad action got %d", w.Code)
	}
}
