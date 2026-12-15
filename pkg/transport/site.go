package transport

import (
	"io/fs"
	"net/http"
	"strings"
)

type SiteHandler struct {
	path   string
	siteFs fs.FS
}

func NewSiteHandler(path string, siteFs fs.FS) *SiteHandler {
	return &SiteHandler{path: path, siteFs: siteFs}
}

func (h *SiteHandler) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc(h.path, h.serveSite)
}

func (h *SiteHandler) serveSite(w http.ResponseWriter, r *http.Request) {
	// Try to serve the requested file
	filePath := strings.TrimPrefix(r.URL.Path, "/")
	if filePath == "" {
		filePath = "index.html"
	}

	// Check if file exists
	if _, err := fs.Stat(h.siteFs, filePath); err == nil {
		// File exists, serve it
		http.FileServer(http.FS(h.siteFs)).ServeHTTP(w, r)
		return
	}

	// File doesn't exist, serve index.html for SPA routing
	r.URL.Path = "/"
	http.FileServer(http.FS(h.siteFs)).ServeHTTP(w, r)
}
