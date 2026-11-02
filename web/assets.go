package web

import (
	"crypto/sha256"
	"embed"
	"fmt"
	"net/http"
	"strings"
)

//go:embed index.html app.js machine.js styles.css validation.html validation.js validation.css icons/*.svg vendor/*
var assets embed.FS

// Handler keeps the frontend and API in the same build, including in Docker.
func Handler() http.Handler {
	html, _ := assets.ReadFile("index.html")
	js, _ := assets.ReadFile("app.js")
	css, _ := assets.ReadFile("styles.css")
	machine, _ := assets.ReadFile("machine.js")
	version := fmt.Sprintf("%x", sha256.Sum256(append(append(js, css...), machine...)))[:16]
	page := strings.ReplaceAll(string(html), "v=20260910", "v="+version)
	files := http.FileServer(http.FS(assets))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-File-Generator-UI", version)
		if r.URL.Path == "/" || r.URL.Path == "/index.html" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, page)
			return
		}
		if r.URL.Path == "/validation" || r.URL.Path == "/validation/" {
			page, _ := assets.ReadFile("validation.html")
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Write(page)
			return
		}
		files.ServeHTTP(w, r)
	})
}
