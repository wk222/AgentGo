package ideruntime

import (
	"fmt"
	"net/url"
	"path/filepath"
	"runtime"
	"strings"
)

// PathToURI converts an absolute filesystem path to a file:// URI.
func PathToURI(p string) string {
	slash := filepath.ToSlash(filepath.Clean(p))
	if !strings.HasPrefix(slash, "/") {
		slash = "/" + slash
	}
	return (&url.URL{Scheme: "file", Path: slash}).String()
}

// URIToPath converts a file:// URI to an absolute OS path.
func URIToPath(uriStr string) (string, error) {
	if !strings.HasPrefix(uriStr, "file://") {
		return "", fmt.Errorf("invalid file URI schema: %q", uriStr)
	}
	u, err := url.Parse(uriStr)
	if err != nil {
		return "", fmt.Errorf("parse file URI: %w", err)
	}
	p := u.Path
	if runtime.GOOS == "windows" && len(p) > 2 && p[0] == '/' && p[2] == ':' {
		p = p[1:] // /C:/foo -> C:/foo
	}
	return filepath.Clean(filepath.FromSlash(p)), nil
}
