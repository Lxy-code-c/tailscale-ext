package main

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSafeJoinRejectsEscape(t *testing.T) {
	root := t.TempDir()
	if _, err := safeJoin(root, "../etc/passwd"); err == nil {
		t.Fatal("expected traversal rejection")
	}
	if _, err := safeJoin(root, "/etc/passwd"); err == nil {
		t.Fatal("expected absolute path rejection")
	}
	os.WriteFile(filepath.Join(root, "ok.txt"), []byte("ok"), 0o644)
	if _, err := safeJoin(root, "ok.txt"); err != nil {
		t.Fatalf("normal file rejected: %v", err)
	}
}

func TestSafeJoinRejectsSymlink(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("s"), 0o644)
	if err := os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(root, "link.txt")); err != nil {
		t.Skip("symlink unsupported:", err)
	}
	if _, err := safeJoin(root, "link.txt"); err == nil {
		t.Fatal("expected symlink rejection")
	}
}

func TestFilesDisabled(t *testing.T) {
	h := newServer(nil, "", false, nil, 8088, "").routes()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/api/files", nil))
	if w.Code != 404 {
		t.Fatalf("want 404 got %d", w.Code)
	}
}

func TestFilesListAndDownload(t *testing.T) {
	root := t.TempDir()
	os.Mkdir(filepath.Join(root, "docs"), 0o755)
	os.WriteFile(filepath.Join(root, "a.txt"), []byte("hello"), 0o644)
	h := newServer(nil, "", false, []string{root}, 8088, "").routes()

	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/api/files?root=0&path=", nil))
	if w.Code != 200 {
		t.Fatalf("list got %d", w.Code)
	}
	var body struct {
		Entries []fileEntry `json:"entries"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Entries) != 2 || !body.Entries[0].Dir {
		t.Fatalf("unexpected entries %+v", body.Entries)
	}

	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/api/files?root=0&path=a.txt", nil))
	if w.Code != 200 || w.Body.String() != "hello" {
		t.Fatalf("download got %d %q", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Header().Get("content-disposition"), "attachment") {
		t.Fatal("missing attachment header")
	}
	if w.Header().Get("x-content-type-options") != "nosniff" {
		t.Fatal("missing nosniff")
	}

	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/api/files?root=0&path=../etc/passwd", nil))
	if w.Code != 403 {
		t.Fatalf("traversal want 403 got %d", w.Code)
	}
}
