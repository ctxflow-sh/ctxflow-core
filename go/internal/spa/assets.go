// Package spa serves the built web app: the static files, the index.html fallback for the app routes, and the
// redirects of the retired and legacy routes. It mirrors server/spa-renderer.ts and the page middleware of the
// Node server.
package spa

import (
	"embed"
	"io/fs"
	"os"
)

// bundled is the web app copied into web/ by `make spa` before `go build`. A build without that step embeds only
// the placeholder, so the binary still builds and serves no app.
//
//go:embed all:web
var bundled embed.FS

// Files returns the files of the web app: the directory dir when it is not empty (CTXFLOW_SPA_DIR), otherwise the
// ones embedded in the binary. The result may have no index.html (a build without the app); the handler then
// answers 404 to every page.
func Files(dir string) fs.FS {
	if dir != "" {
		return os.DirFS(dir)
	}
	sub, err := fs.Sub(bundled, "web")
	if err != nil {
		panic("embedded web app: " + err.Error()) // the path is a constant that the embed directive guarantees
	}
	return sub
}
