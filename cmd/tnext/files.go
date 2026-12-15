package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

type fileEntry struct {
	Name  string `json:"name"`
	Dir   bool   `json:"dir"`
	Size  int64  `json:"size"`
	MTime string `json:"mtime"`
}

// safeJoin 只允许白名单根目录内的相对路径；逐段拒绝符号链接，最后再核对解析后的真实路径。
func safeJoin(root, rel string) (string, error) {
	if strings.ContainsRune(rel, 0) {
		return "", errors.New("路径无效")
	}
	rel = filepath.FromSlash(rel)
	if filepath.IsAbs(rel) {
		return "", errors.New("不允许绝对路径")
	}
	clean := filepath.Clean(rel)
	if clean == "." {
		clean = ""
	}
	full := filepath.Join(root, clean)
	rootEval, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	cur := root
	for _, part := range strings.Split(filepath.ToSlash(clean), "/") {
		if part == "" || part == "." {
			continue
		}
		cur = filepath.Join(cur, part)
		info, err := os.Lstat(cur)
		if err != nil {
			return "", err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return "", errors.New("不允许跟随符号链接")
		}
	}
	eval, err := filepath.EvalSymlinks(full)
	if err != nil {
		return "", err
	}
	if eval != rootEval && !strings.HasPrefix(eval, rootEval+string(os.PathSeparator)) {
		return "", errors.New("路径越界")
	}
	return eval, nil
}

func (s *Server) handleFiles(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, 405, map[string]any{"error": "方法不允许"})
		return
	}
	if len(s.files) == 0 {
		writeJSON(w, 404, map[string]any{"error": "未配置只读文件根目录，请用 -files 指定"})
		return
	}
	rootIdx := 0
	if v := r.URL.Query().Get("root"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 || n >= len(s.files) {
			writeJSON(w, 400, map[string]any{"error": "root 无效"})
			return
		}
		rootIdx = n
	}
	root := s.files[rootIdx]
	rel := r.URL.Query().Get("path")
	full, err := safeJoin(root, rel)
	if err != nil {
		addActivity("file", filepath.Base(root), "拒绝访问 "+rel+"："+err.Error())
		writeJSON(w, 403, map[string]any{"error": err.Error()})
		return
	}
	info, err := os.Stat(full)
	if err != nil {
		writeJSON(w, 404, map[string]any{"error": "文件不存在"})
		return
	}
	if info.IsDir() {
		entries, err := os.ReadDir(full)
		if err != nil {
			writeJSON(w, 403, map[string]any{"error": "无法读取目录"})
			return
		}
		out := make([]fileEntry, 0, len(entries))
		for _, e := range entries {
			if len(out) >= 500 {
				break
			}
			fi, err := e.Info()
			if err != nil {
				continue
			}
			out = append(out, fileEntry{Name: e.Name(), Dir: e.IsDir(), Size: fi.Size(), MTime: fi.ModTime().Format("2006-01-02 15:04")})
		}
		sort.Slice(out, func(i, j int) bool {
			if out[i].Dir != out[j].Dir {
				return out[i].Dir
			}
			return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
		})
		w.Header().Set("content-type", "application/json; charset=utf-8")
		w.Header().Set("cache-control", "no-store")
		_ = json.NewEncoder(w).Encode(map[string]any{"roots": s.files, "root": rootIdx, "path": rel, "entries": out})
		addActivity("file", filepath.Base(root), "浏览 "+filepath.ToSlash(filepath.Join(rel)))
		return
	}
	if info.Size() > 20<<20 {
		writeJSON(w, 413, map[string]any{"error": "单文件上限 20 MB，请在目标机上直接取大文件"})
		return
	}
	f, err := os.Open(full)
	if err != nil {
		writeJSON(w, 403, map[string]any{"error": "无法打开文件"})
		return
	}
	defer f.Close()
	w.Header().Set("content-type", "application/octet-stream")
	w.Header().Set("content-disposition", `attachment; filename="`+sanitizeFilename(filepath.Base(full))+`"`)
	w.Header().Set("x-content-type-options", "nosniff")
	w.Header().Set("cache-control", "no-store")
	_, _ = f.WriteTo(w)
	addActivity("file", filepath.Base(root), "下载 "+filepath.ToSlash(filepath.Join(rel)))
}

func sanitizeFilename(s string) string {
	s = strings.Map(func(r rune) rune {
		if r == '"' || r == '\\' || r < 32 || r == 127 {
			return '_'
		}
		return r
	}, s)
	if s == "" {
		return "download"
	}
	return s
}
