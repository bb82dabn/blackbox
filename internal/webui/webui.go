// Package webui embeds the built production frontend. Run `make frontend`
// (or `npm run build` in frontend/) before building the Go binary.
package webui

import (
	"embed"
	"io/fs"
	"net/http"
	"os"
	"path"
	"strings"
)

//go:embed all:dist
var embedded embed.FS

// Handler serves the single-page application. Static assets are served
// directly; unknown non-API paths fall back to index.html for client routing.
func Handler() http.Handler {
	if dir := strings.TrimSpace(os.Getenv("BLACKBOX_WEB_DIR")); dir != "" {
		return spaHandler(http.Dir(dir), os.DirFS(dir))
	}
	sub, err := fs.Sub(embedded, "dist")
	if err != nil {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "frontend assets unavailable", http.StatusServiceUnavailable)
		})
	}
	return spaHandler(http.FS(sub), sub)
}

func spaHandler(dirs http.FileSystem, files fs.FS) http.Handler {
	fileServer := http.FileServer(dirs)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if p == "" || p == "." {
			p = "index.html"
		}
		f, err := files.Open(p)
		if err == nil {
			st, serr := f.Stat()
			_ = f.Close()
			if serr == nil && !st.IsDir() {
				if strings.HasPrefix(p, "assets/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				} else {
					w.Header().Set("Cache-Control", "no-cache")
				}
				fileServer.ServeHTTP(w, r)
				return
			}
		}
		// SPA fallback.
		index, err := files.Open("index.html")
		if err != nil {
			http.Error(w, "BlackBox frontend is not built yet. Build frontend/ and place dist assets in internal/webui/dist.", http.StatusServiceUnavailable)
			return
		}
		defer index.Close()
		data, err := fs.ReadFile(files, "index.html")
		if err != nil {
			http.Error(w, "index.html unreadable", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(data)
	})
}
