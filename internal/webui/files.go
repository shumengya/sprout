package webui

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// imageTypes 是 /api/files 放行的扩展名与对应类型。会话图片由记录器按内容哈希命名，扩展名来自它自己的类型判断。
var imageTypes = map[string]string{
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp",
}

// handleFile 是 GET /api/files/{path...}：读当前会话的图片。path 是事件里 images[].path 的值，
// 相对会话文件所在目录（形如 <会话名>.images/<哈希>.png）。只放行 sessions/ 下 .images 目录里的图片文件。
func (s *Server) handleFile(w http.ResponseWriter, r *http.Request) {
	full, ok := s.resolveImage(r.PathValue("path"))
	if !ok {
		writeJSONError(w, http.StatusNotFound, "没有这个文件")
		return
	}
	f, err := os.Open(full)
	if err != nil {
		writeJSONError(w, http.StatusNotFound, "没有这个文件")
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		writeJSONError(w, http.StatusNotFound, "没有这个文件")
		return
	}
	w.Header().Set("Content-Type", imageTypes[strings.ToLower(filepath.Ext(full))])
	w.Header().Set("Cache-Control", "private, max-age=3600")
	http.ServeContent(w, r, "", info.ModTime(), f)
}

// resolveImage 把请求的相对路径解析成磁盘上的文件，任何一项检查不通过都返回 false。
func (s *Server) resolveImage(rel string) (string, bool) {
	sp := s.b.currentSessionPath()
	if sp == "" || s.opts.SessionsDir == "" || rel == "" || strings.Contains(rel, "\\") || filepath.IsAbs(rel) {
		return "", false
	}
	if _, ok := imageTypes[strings.ToLower(filepath.Ext(rel))]; !ok {
		return "", false
	}
	base := filepath.Dir(sp)
	full := filepath.Join(base, filepath.FromSlash(rel))
	if !within(base, full) || !within(s.opts.SessionsDir, full) {
		return "", false
	}
	dir := filepath.Dir(full)
	if !strings.HasSuffix(filepath.Base(dir), ".images") {
		return "", false
	}
	// 不跟随符号链接：图片目录和文件本身都必须是普通的目录和文件。
	if di, err := os.Lstat(dir); err != nil || !di.IsDir() {
		return "", false
	}
	if fi, err := os.Lstat(full); err != nil || !fi.Mode().IsRegular() {
		return "", false
	}
	return full, true
}

// within 报告 p 是否在 dir 里面（不含 dir 本身）。
func within(dir, p string) bool {
	rel, err := filepath.Rel(dir, p)
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}
