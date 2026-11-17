package hostui

import (
	"net/http"
	"os"
	"strings"
)

// ServeAttachment serves one uploaded attachment from dir for a GET or HEAD of
// /attachments/<name>. Attachments are single files; os.Root keeps a symlink or
// an encoded separator from turning this route into a reader outside dir.
func ServeAttachment(w http.ResponseWriter, r *http.Request, dir string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	name := strings.TrimPrefix(r.URL.Path, "/attachments/")
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\:") || strings.IndexByte(name, 0) >= 0 {
		http.NotFound(w, r)
		return
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer root.Close()
	file, err := root.Open(name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	// Attachments can contain user-supplied markup. A sandboxed response must not
	// execute scripts with the desktop application's origin privileges.
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'; img-src data:; style-src 'unsafe-inline'")
	http.ServeContent(w, r, info.Name(), info.ModTime(), file)
}
