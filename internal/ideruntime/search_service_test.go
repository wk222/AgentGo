package ideruntime_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"agentgo/internal/ideruntime"
)

func TestSearchFilesFollowsTheCurrentWorkspaceRoot(t *testing.T) {
	sup, err := ideruntime.NewProcessSupervisor()
	if err != nil {
		t.Fatalf("NewProcessSupervisor: %v", err)
	}
	defer sup.Close()

	first, second := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(first, "alpha.go"), []byte("package a"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(second, "beta.go"), []byte("package b"), 0o644); err != nil {
		t.Fatal(err)
	}

	root := first
	svc := ideruntime.NewSearchService(sup, func() string { return root })
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	files, err := svc.SearchFiles(ctx, "alpha", 10)
	if err != nil {
		t.Fatalf("SearchFiles: %v", err)
	}
	if len(files) != 1 || files[0] != ideruntime.PathToURI(filepath.Join(first, "alpha.go")) {
		t.Fatalf("first root: got %v", files)
	}

	root = second // the user switched workspace: the next search must look there
	files, err = svc.SearchFiles(ctx, "beta", 10)
	if err != nil {
		t.Fatalf("SearchFiles: %v", err)
	}
	if len(files) != 1 || files[0] != ideruntime.PathToURI(filepath.Join(second, "beta.go")) {
		t.Fatalf("second root: got %v", files)
	}
}

func TestFileURIRoundTrip(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a b", "c.txt")
	got, err := ideruntime.URIToPath(ideruntime.PathToURI(p))
	if err != nil || got != filepath.Clean(p) {
		t.Fatalf("round trip: got %q, err %v, want %q", got, err, p)
	}
	if _, err := ideruntime.URIToPath("/not/a/uri"); err == nil {
		t.Fatal("a path without the file:// scheme must be rejected")
	}
}
