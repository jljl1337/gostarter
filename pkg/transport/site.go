package transport

import (
	"io/fs"
	"net/http"
	"strings"
)

// SiteRouter serves a static site (typically a SPA) from an fs.FS,
// falling back to index.html for unknown paths.
type SiteRouter struct {
	path   string
	siteFs fs.FS
}

// NewSiteRouter mounts siteFs at path. The path is normalized to end in "/"
// so it is registered as a subtree pattern in http.ServeMux.
func NewSiteRouter(path string, siteFs fs.FS) *SiteRouter {
	if !strings.HasSuffix(path, "/") {
		path += "/"
	}
	return &SiteRouter{path: path, siteFs: siteFs}
}

// Route implements Router.
func (h *SiteRouter) Route() []Route {
	prefix := strings.TrimSuffix(h.path, "/") // "/app/" -> "/app", "/" -> ""

	return []Route{
		{
			Pattern: h.path,
			Handler: http.StripPrefix(prefix, http.HandlerFunc(h.serveSite)),
		},
	}
}

func (h *SiteRouter) serveSite(w http.ResponseWriter, r *http.Request) {
	// r.URL.Path is relative to the site root here (prefix already stripped)
	filePath := strings.TrimPrefix(r.URL.Path, "/")
	if filePath == "" {
		filePath = "index.html"
	}

	fileServer := http.FileServer(http.FS(h.siteFs))

	// Serve the file if it exists and is a regular file
	if info, err := fs.Stat(h.siteFs, filePath); err == nil && !info.IsDir() {
		fileServer.ServeHTTP(w, r)
		return
	}

	// SPA fallback
	r.URL.Path = "/"
	fileServer.ServeHTTP(w, r)
}
