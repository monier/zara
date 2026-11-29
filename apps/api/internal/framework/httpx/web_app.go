package httpx

import (
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
)

const indexFile = "index.html"

// WebApp serves the built single-page app from webDir. A path naming a file is served as that file
// (hashed assets under assets/ are cached for a year); any other path receives index.html, so the
// client router answers `/`, `/v` and their sub-paths. It never sees /api/*: that prefix is routed to
// the API before this handler. Paths cannot leave webDir — os.DirFS refuses `..` after cleaning.
func WebApp(webDir string) http.Handler {
	root := os.DirFS(webDir)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			Failure(w, http.StatusMethodNotAllowed, CodeMethodNotAllowed, "Method not allowed.")
			return
		}

		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if name != "" && name != indexFile && serveFile(w, r, root, name) {
			return
		}
		if !serveFile(w, r, root, indexFile) {
			Failure(w, http.StatusNotFound, CodeNotFound, "The web app is not installed.")
		}
	})
}

// serveFile writes the named regular file and reports whether it existed.
func serveFile(w http.ResponseWriter, r *http.Request, root fs.FS, name string) bool {
	file, err := root.Open(name)
	if err != nil {
		return false
	}
	defer func() { _ = file.Close() }()

	info, err := file.Stat()
	if err != nil || info.IsDir() {
		return false
	}
	content, ok := file.(io.ReadSeeker)
	if !ok {
		return false
	}

	if strings.HasPrefix(name, "assets/") {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "no-cache")
	}
	http.ServeContent(w, r, info.Name(), info.ModTime(), content)
	return true
}

// ErrWebAppMissing reports a web folder without index.html.
var ErrWebAppMissing = errors.New("web app missing")

// CheckWebApp reports whether webDir holds an index.html.
func CheckWebApp(webDir string) error {
	info, err := os.Stat(filepath.Join(webDir, indexFile))
	if err != nil || info.IsDir() {
		return ErrWebAppMissing
	}
	return nil
}
