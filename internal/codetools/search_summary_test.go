package codetools

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

// The summary is the one line the person sees; Content is what the model reads. They are worked out in the same
// place from the same numbers, and these tests hold them to saying the same thing.

func TestGlobSummaryCountsTheFilesListed(t *testing.T) {
	dir := t.TempDir()
	tree := seedTree(t, dir)
	s := walkerSearcher(dir)

	res := s.glob(context.Background(), "", "", globArgs{Pattern: "**/*.go", Path: tree})
	if res.Summary != "3 个文件" {
		t.Fatalf("summary = %q, want 3 个文件", res.Summary)
	}
	if !strings.Contains(res.Content, "3 files match") {
		t.Fatalf("the text for the model no longer says 3 files, so the summary disagrees with it:\n%s", res.Content)
	}
}

func TestGlobSummaryOfNothingSaysSo(t *testing.T) {
	dir := t.TempDir()
	s := walkerSearcher(dir)

	res := s.glob(context.Background(), "", "", globArgs{Pattern: "**/*.nothing", Path: dir})
	if res.Summary != "没有匹配的文件" {
		t.Fatalf("summary = %q", res.Summary)
	}
}

func TestGlobSummaryOfACutListIsNotATotal(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 7; i++ {
		writeLines(t, filepath.Join(dir, fmt.Sprintf("f%d.txt", i)), "hit")
	}
	s := limitedSearcher(dir, 3)

	res := s.glob(context.Background(), "", "", globArgs{Pattern: "*.txt", Path: dir})
	if !strings.Contains(res.Summary, "还有更多") {
		t.Fatalf("a list cut at the limit must not read as the whole: %q", res.Summary)
	}
	if !strings.HasPrefix(res.Summary, "3 个文件") {
		t.Fatalf("the cut list shows 3 files, the summary says %q", res.Summary)
	}
}

func TestGrepSummaryCountsMatchesAndFiles(t *testing.T) {
	dir := t.TempDir()
	writeLines(t, filepath.Join(dir, "a.txt"), "营收增长", "无关", "营收增长")
	writeLines(t, filepath.Join(dir, "b.txt"), "营收增长")
	s := walkerSearcher(dir)

	res := s.grep(context.Background(), "", "", grepArgs{Pattern: "营收增长", Path: dir})
	if res.Summary != "3 处匹配，分布在 2 个文件" {
		t.Fatalf("summary = %q\n%s", res.Summary, res.Content)
	}
	if !strings.Contains(res.Content, "3 matches in 2 files") {
		t.Fatalf("the text for the model says something else than the summary:\n%s", res.Content)
	}
}

func TestGrepSummaryIsTheSameInEveryOutputMode(t *testing.T) {
	dir := t.TempDir()
	writeLines(t, filepath.Join(dir, "a.txt"), "hit", "hit")
	writeLines(t, filepath.Join(dir, "b.txt"), "hit")
	s := walkerSearcher(dir)

	for _, mode := range []string{modeContent, modeFiles, modeCount} {
		res := s.grep(context.Background(), "", "", grepArgs{Pattern: "hit", Path: dir, OutputMode: mode})
		if res.Summary != "3 处匹配，分布在 2 个文件" {
			t.Errorf("mode %s: summary = %q", mode, res.Summary)
		}
	}
}

func TestGrepSummaryOfNothingSaysSo(t *testing.T) {
	dir := t.TempDir()
	writeLines(t, filepath.Join(dir, "a.txt"), "other")
	s := walkerSearcher(dir)

	res := s.grep(context.Background(), "", "", grepArgs{Pattern: "absent", Path: dir})
	if res.Summary != "没有找到匹配" {
		t.Fatalf("summary = %q", res.Summary)
	}
}

func TestGrepSummaryOfASearchThatStoppedEarlyIsALowerBound(t *testing.T) {
	// The model's text keeps "at least N" apart from "N"; so does the line the person reads.
	got := grepSummary(searchResult{matches: make([]grepMatch, 5), capped: true})
	if !strings.HasPrefix(got, "至少 5 处匹配") {
		t.Fatalf("a capped search read as a total: %q", got)
	}
}

func TestAFailedSearchHasNoSummary(t *testing.T) {
	s := walkerSearcher(t.TempDir())

	res := s.grep(context.Background(), "", "", grepArgs{Pattern: ""})
	if !res.IsError || res.Summary != "" {
		t.Fatalf("a failure must not look like a finding: error=%v summary=%q", res.IsError, res.Summary)
	}
}
