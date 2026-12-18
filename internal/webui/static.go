package webui

import (
	"embed"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

// embedded 是前端构建产物（pnpm --dir web build 输出到这里）。仓库里只提交 placeholder.html，
// 没构建前端时 go build 照样成功，页面显示占位说明。
//
//go:embed dist
var embedded embed.FS

const (
	indexFile       = "index.html"
	placeholderFile = "placeholder.html"
)

// handleStatic 返回前端文件；找不到的路径交给前端路由，返回 index.html（没构建时是占位页）。
func (s *Server) handleStatic(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if name == "api" || strings.HasPrefix(name, "api/") {
		// 写错的接口地址不能被单页应用回退吞掉，否则前端拿到一个 HTML 当 JSON 解析。
		writeJSONError(w, http.StatusNotFound, "没有这个接口")
		return
	}
	if name == "" || name == indexFile || name == placeholderFile {
		s.serveIndex(w, r)
		return
	}
	if info, err := fs.Stat(s.dist, name); err == nil && !info.IsDir() {
		if strings.HasPrefix(name, "assets/") {
			// Vite 产物的文件名带内容哈希，内容变了名字就变，可以永久缓存。
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		// 部分系统将 .svg 注册为 image/svg，浏览器无法按 SVG 解码。
		if strings.EqualFold(path.Ext(name), ".svg") {
			w.Header().Set("Content-Type", "image/svg+xml")
		}
		http.ServeFileFS(w, r, s.dist, name)
		return
	}
	s.serveIndex(w, r)
}

// serveIndex 返回入口页。no-cache：升级 sprout 后刷新页面就能拿到新前端。
func (s *Server) serveIndex(w http.ResponseWriter, r *http.Request) {
	data, err := fs.ReadFile(s.dist, indexFile)
	if err != nil {
		data, err = fs.ReadFile(s.dist, placeholderFile)
	}
	if err != nil {
		http.Error(w, "前端文件缺失", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Write(data)
}
