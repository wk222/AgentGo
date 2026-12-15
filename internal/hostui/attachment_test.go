package hostui

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAttachmentBoundaryAndActiveContentSandbox(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "ok.txt"), []byte("allowed"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "folder"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/attachments/..%5csecret", "/attachments/../secret", "/attachments/C:%5csecret", "/attachments/folder", "/attachments/"} {
		req := httptest.NewRequest("GET", "http://wails.localhost"+path, nil)
		w := httptest.NewRecorder()
		ServeAttachment(w, req, root)
		if w.Code != 404 {
			t.Fatal(path, w.Code)
		}
	}
	req := httptest.NewRequest("GET", "http://wails.localhost/attachments/ok.txt", nil)
	w := httptest.NewRecorder()
	ServeAttachment(w, req, root)
	if w.Code != 200 || w.Body.String() != "allowed" || !strings.Contains(w.Header().Get("Content-Security-Policy"), "sandbox") {
		t.Fatal(w.Code, w.Body.String())
	}
	req = httptest.NewRequest("POST", "http://wails.localhost/attachments/ok.txt", nil)
	w = httptest.NewRecorder()
	ServeAttachment(w, req, root)
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatal(w.Code)
	}
}

func TestAttachmentRejectsSymlinkOutsideRoot(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("SECRET"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "link.txt")); err != nil {
		t.Skip("symlink privilege unavailable")
	}
	req := httptest.NewRequest("GET", "http://wails.localhost/attachments/link.txt", nil)
	w := httptest.NewRecorder()
	ServeAttachment(w, req, root)
	if w.Code != 404 || strings.Contains(w.Body.String(), "SECRET") {
		t.Fatal(w.Code, w.Body.String())
	}
}
