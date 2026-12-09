package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/cloudwego/eino/components/tool/utils"
)

// GitHub pull-request toolchain: create, inspect, check CI, read and reply to
// review comments. Uses the REST API directly so no `gh` CLI install is needed.
// Auth comes from GITHUB_TOKEN or GH_TOKEN; the token is never logged or echoed.

var githubAPIBase = "https://api.github.com" // overridable in tests

func githubToken() string {
	if t := os.Getenv("GITHUB_TOKEN"); t != "" {
		return t
	}
	return os.Getenv("GH_TOKEN")
}

type ghError struct {
	StatusCode int
	Message    string
}

func (e *ghError) Error() string { return fmt.Sprintf("github: HTTP %d: %s", e.StatusCode, e.Message) }

func githubRequest(ctx context.Context, method, path string, query url.Values, body any, out any) error {
	token := githubToken()
	if token == "" {
		return fmt.Errorf("github: no token — set GITHUB_TOKEN or GH_TOKEN")
	}
	u := strings.TrimRight(githubAPIBase, "/") + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 300 {
		msg := string(data)
		var parsed struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(data, &parsed) == nil && parsed.Message != "" {
			msg = parsed.Message
		}
		if len(msg) > 400 {
			msg = msg[:400]
		}
		return &ghError{StatusCode: resp.StatusCode, Message: msg}
	}
	if out != nil {
		if err := json.Unmarshal(data, out); err != nil {
			return fmt.Errorf("github: decode response: %w", err)
		}
	}
	return nil
}

func normalizeRepo(repo string) (string, error) {
	repo = strings.TrimSpace(repo)
	repo = strings.TrimPrefix(repo, "https://github.com/")
	repo = strings.TrimPrefix(repo, "git@github.com:")
	repo = strings.TrimSuffix(repo, ".git")
	repo = strings.Trim(repo, "/")
	parts := strings.Split(repo, "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", fmt.Errorf("github: repo must be owner/name, got %q", repo)
	}
	return repo, nil
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// ---------- github_create_pr ----------

type githubCreatePRInput struct {
	Repo  string `json:"repo,omitempty" jsonschema:"description=owner/name of the repository; defaults to the origin remote when inside a git workspace"`
	Title string `json:"title" jsonschema:"required"`
	Body  string `json:"body,omitempty"`
	Head  string `json:"head,omitempty" jsonschema:"description=branch containing the changes; defaults to the current git branch"`
	Base  string `json:"base,omitempty" jsonschema:"description=target branch, default main"`
	Draft bool   `json:"draft,omitempty"`
}

type githubCreatePROutput struct {
	Number  int    `json:"number"`
	URL     string `json:"url"`
	HTMLURL string `json:"html_url"`
	State   string `json:"state"`
	Error   string `json:"error,omitempty"`
}

func registerGitHubTools(r *Registry, workspaceRoot ...string) error {
	root := ""
	if len(workspaceRoot) > 0 {
		root = workspaceRoot[0]
	}
	if err := registerGitHubCreatePR(r, root); err != nil {
		return err
	}
	if err := registerGitHubViewPR(r); err != nil {
		return err
	}
	if err := registerGitHubPRChecks(r); err != nil {
		return err
	}
	if err := registerGitHubPRComments(r); err != nil {
		return err
	}
	if err := registerGitHubPRFiles(r); err != nil {
		return err
	}
	if err := registerGitHubPRReviewSummary(r); err != nil {
		return err
	}
	if err := registerGitHubReplyPR(r); err != nil {
		return err
	}
	if err := registerGitHubActionsLogs(r); err != nil {
		return err
	}
	return nil
}

func registerGitHubCreatePR(r *Registry, workspaceRoot ...string) error {
	root := ""
	if len(workspaceRoot) > 0 {
		root = workspaceRoot[0]
	}
	t, err := utils.InferTool("github_create_pr",
		"Create a GitHub pull request. Requires GITHUB_TOKEN or GH_TOKEN in the environment. Returns the PR number and URL.",
		func(ctx context.Context, in githubCreatePRInput) (githubCreatePROutput, error) {
			repoText := strings.TrimSpace(in.Repo)
			head := strings.TrimSpace(in.Head)
			if root != "" {
				ws := workspaceRootFor(ctx, root)
				if repoText == "" {
					remote, stderr, err := runGitCommand(ctx, ws, "remote", "get-url", "origin")
					if err != nil {
						return githubCreatePROutput{Error: "repo omitted and origin remote is unavailable: " + strings.TrimSpace(stderr)}, nil
					}
					repoText = strings.TrimSpace(remote)
				}
				if head == "" {
					var err error
					head, err = currentGitBranch(ctx, ws)
					if err != nil {
						return githubCreatePROutput{Error: "head omitted and current branch is unavailable: " + err.Error()}, nil
					}
				}
			}
			if repoText == "" {
				return githubCreatePROutput{Error: "repo is required when no workspace origin remote is available"}, nil
			}
			if head == "" {
				return githubCreatePROutput{Error: "head is required when no workspace current branch is available"}, nil
			}
			repo, err := normalizeRepo(repoText)
			if err != nil {
				return githubCreatePROutput{Error: err.Error()}, nil
			}
			base := in.Base
			if base == "" {
				base = "main"
			}
			payload := map[string]any{
				"title": in.Title,
				"body":  in.Body,
				"head":  head,
				"base":  base,
				"draft": in.Draft,
			}
			var pr struct {
				Number  int    `json:"number"`
				URL     string `json:"url"`
				HTMLURL string `json:"html_url"`
				State   string `json:"state"`
			}
			if err := githubRequest(ctx, http.MethodPost, "/repos/"+repo+"/pulls", nil, payload, &pr); err != nil {
				return githubCreatePROutput{Error: err.Error()}, nil
			}
			return githubCreatePROutput{Number: pr.Number, URL: pr.URL, HTMLURL: pr.HTMLURL, State: pr.State}, nil
		})
	if err != nil {
		return err
	}
	r.AddTool(t)
	return nil
}

// ---------- github_view_pr ----------

type githubViewPRInput struct {
	Repo   string `json:"repo" jsonschema:"required,description=owner/name"`
	Number int    `json:"number" jsonschema:"required"`
}

type githubViewPROutput struct {
	Number      int    `json:"number"`
	Title       string `json:"title"`
	State       string `json:"state"`
	Draft       bool   `json:"draft"`
	Mergeable   string `json:"mergeable"`
	HeadSHA     string `json:"head_sha"`
	HeadRef     string `json:"head_ref"`
	BaseRef     string `json:"base_ref"`
	HTMLURL     string `json:"html_url"`
	Body        string `json:"body,omitempty"`
	Comments    int    `json:"comments"`
	RevComments int    `json:"review_comments"`
	Error       string `json:"error,omitempty"`
}

func registerGitHubViewPR(r *Registry) error {
	t, err := utils.InferTool("github_view_pr",
		"View a GitHub pull request: state, mergeability, head SHA, comment counts.",
		func(ctx context.Context, in githubViewPRInput) (githubViewPROutput, error) {
			repo, err := normalizeRepo(in.Repo)
			if err != nil {
				return githubViewPROutput{Error: err.Error()}, nil
			}
			var pr struct {
				Number      int    `json:"number"`
				Title       string `json:"title"`
				State       string `json:"state"`
				Draft       bool   `json:"draft"`
				HTMLURL     string `json:"html_url"`
				Body        string `json:"body"`
				Comments    int    `json:"comments"`
				RevComments int    `json:"review_comments"`
				Mergeable   *bool  `json:"mergeable"`
				Head        struct {
					SHA string `json:"sha"`
					Ref string `json:"ref"`
				} `json:"head"`
				Base struct {
					Ref string `json:"ref"`
				} `json:"base"`
			}
			path := fmt.Sprintf("/repos/%s/pulls/%d", repo, in.Number)
			if err := githubRequest(ctx, http.MethodGet, path, nil, nil, &pr); err != nil {
				return githubViewPROutput{Error: err.Error()}, nil
			}
			mergeable := "unknown"
			if pr.Mergeable != nil {
				if *pr.Mergeable {
					mergeable = "mergeable"
				} else {
					mergeable = "conflicting"
				}
			}
			return githubViewPROutput{
				Number: pr.Number, Title: pr.Title, State: pr.State, Draft: pr.Draft,
				Mergeable: mergeable, HeadSHA: pr.Head.SHA, HeadRef: pr.Head.Ref,
				BaseRef: pr.Base.Ref, HTMLURL: pr.HTMLURL, Body: truncateRunes(pr.Body, 2000),
				Comments: pr.Comments, RevComments: pr.RevComments,
			}, nil
		})
	if err != nil {
		return err
	}
	r.AddTool(t)
	return nil
}

// ---------- github_pr_checks ----------

type githubPRChecksInput struct {
	Repo   string `json:"repo" jsonschema:"required,description=owner/name"`
	Number int    `json:"number" jsonschema:"required"`
}

type githubCheck struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion,omitempty"`
	HTMLURL    string `json:"html_url,omitempty"`
}

type githubPRChecksOutput struct {
	HeadSHA   string        `json:"head_sha"`
	Checks    []githubCheck `json:"checks"`
	Pending   int           `json:"pending"`
	Failing   int           `json:"failing"`
	Succeeded int           `json:"succeeded"`
	Error     string        `json:"error,omitempty"`
}

func registerGitHubPRChecks(r *Registry) error {
	t, err := utils.InferTool("github_pr_checks",
		"List CI check runs for a pull request's head commit, with counts of pending/failing/succeeded checks.",
		func(ctx context.Context, in githubPRChecksInput) (githubPRChecksOutput, error) {
			repo, err := normalizeRepo(in.Repo)
			if err != nil {
				return githubPRChecksOutput{Error: err.Error()}, nil
			}
			var pr struct {
				Head struct {
					SHA string `json:"sha"`
				} `json:"head"`
			}
			if err := githubRequest(ctx, http.MethodGet, fmt.Sprintf("/repos/%s/pulls/%d", repo, in.Number), nil, nil, &pr); err != nil {
				return githubPRChecksOutput{Error: err.Error()}, nil
			}
			out := githubPRChecksOutput{HeadSHA: pr.Head.SHA}
			var runs struct {
				CheckRuns []struct {
					ID         int64  `json:"id"`
					Name       string `json:"name"`
					Status     string `json:"status"`
					Conclusion string `json:"conclusion"`
					HTMLURL    string `json:"html_url"`
				} `json:"check_runs"`
			}
			q := url.Values{"per_page": {"100"}}
			err = githubRequest(ctx, http.MethodGet, fmt.Sprintf("/repos/%s/commits/%s/check-runs", repo, pr.Head.SHA), q, nil, &runs)
			if err != nil {
				return githubPRChecksOutput{Error: err.Error()}, nil
			}
			for _, c := range runs.CheckRuns {
				out.Checks = append(out.Checks, githubCheck{ID: c.ID, Name: c.Name, Status: c.Status, Conclusion: c.Conclusion, HTMLURL: c.HTMLURL})
				switch {
				case c.Status != "completed":
					out.Pending++
				case c.Conclusion == "success" || c.Conclusion == "neutral" || c.Conclusion == "skipped":
					out.Succeeded++
				default:
					out.Failing++
				}
			}
			return out, nil
		})
	if err != nil {
		return err
	}
	r.AddTool(t)
	return nil
}

// ---------- github_pr_comments ----------

type githubPRCommentsInput struct {
	Repo   string `json:"repo" jsonschema:"required,description=owner/name"`
	Number int    `json:"number" jsonschema:"required"`
}

type githubComment struct {
	ID        int64  `json:"id"`
	Kind      string `json:"kind"` // "issue" (conversation) or "review" (inline on diff)
	Author    string `json:"author"`
	Body      string `json:"body"`
	Path      string `json:"path,omitempty"`
	Line      int    `json:"line,omitempty"`
	Created   string `json:"created_at"`
	InReplyTo int64  `json:"in_reply_to,omitempty"`
	HTMLURL   string `json:"html_url,omitempty"`
}

type githubPRCommentsOutput struct {
	Comments []githubComment `json:"comments"`
	Count    int             `json:"count"`
	Error    string          `json:"error,omitempty"`
}

func registerGitHubPRComments(r *Registry) error {
	t, err := utils.InferTool("github_pr_comments",
		"List conversation and inline review comments on a pull request, oldest first.",
		func(ctx context.Context, in githubPRCommentsInput) (githubPRCommentsOutput, error) {
			repo, err := normalizeRepo(in.Repo)
			if err != nil {
				return githubPRCommentsOutput{Error: err.Error()}, nil
			}
			out := githubPRCommentsOutput{}
			q := url.Values{"per_page": {"100"}}
			var issueComments []struct {
				ID        int64  `json:"id"`
				Body      string `json:"body"`
				HTMLURL   string `json:"html_url"`
				CreatedAt string `json:"created_at"`
				User      struct {
					Login string `json:"login"`
				} `json:"user"`
			}
			if err := githubRequest(ctx, http.MethodGet, fmt.Sprintf("/repos/%s/issues/%d/comments", repo, in.Number), q, nil, &issueComments); err != nil {
				return githubPRCommentsOutput{Error: err.Error()}, nil
			}
			for _, c := range issueComments {
				out.Comments = append(out.Comments, githubComment{
					ID: c.ID, Kind: "issue", Author: c.User.Login,
					Body: truncateRunes(c.Body, 2000), Created: c.CreatedAt, HTMLURL: c.HTMLURL,
				})
			}
			var reviewComments []struct {
				ID          int64  `json:"id"`
				Body        string `json:"body"`
				Path        string `json:"path"`
				Line        int    `json:"line"`
				CreatedAt   string `json:"created_at"`
				InReplyToID int64  `json:"in_reply_to_id"`
				HTMLURL     string `json:"html_url"`
				User        struct {
					Login string `json:"login"`
				} `json:"user"`
			}
			if err := githubRequest(ctx, http.MethodGet, fmt.Sprintf("/repos/%s/pulls/%d/comments", repo, in.Number), q, nil, &reviewComments); err != nil {
				return githubPRCommentsOutput{Error: err.Error()}, nil
			}
			for _, c := range reviewComments {
				out.Comments = append(out.Comments, githubComment{
					ID: c.ID, Kind: "review", Author: c.User.Login, Path: c.Path, Line: c.Line,
					Body: truncateRunes(c.Body, 2000), Created: c.CreatedAt,
					InReplyTo: c.InReplyToID, HTMLURL: c.HTMLURL,
				})
			}
			out.Count = len(out.Comments)
			return out, nil
		})
	if err != nil {
		return err
	}
	r.AddTool(t)
	return nil
}

// ---------- github_pr_files ----------

type githubPRFilesInput struct {
	Repo     string `json:"repo" jsonschema:"required,description=owner/name"`
	Number   int    `json:"number" jsonschema:"required"`
	StatOnly bool   `json:"stat_only,omitempty" jsonschema:"description=return only file names and line counts, omitting patch excerpts"`
	MaxFiles int    `json:"max_files,omitempty" jsonschema:"description=maximum files to return, default 100, maximum 300"`
}

type githubPRFile struct {
	Filename         string `json:"filename"`
	PreviousFilename string `json:"previous_filename,omitempty"`
	Status           string `json:"status"`
	Additions        int    `json:"additions"`
	Deletions        int    `json:"deletions"`
	Changes          int    `json:"changes"`
	Patch            string `json:"patch,omitempty"`
	PatchTruncated   bool   `json:"patch_truncated,omitempty"`
}

type githubPRFilesOutput struct {
	Files          []githubPRFile `json:"files"`
	Count          int            `json:"count"`
	TotalAdditions int            `json:"total_additions"`
	TotalDeletions int            `json:"total_deletions"`
	Truncated      bool           `json:"truncated"`
	Error          string         `json:"error,omitempty"`
}

func registerGitHubPRFiles(r *Registry) error {
	t, err := utils.InferTool("github_pr_files",
		"List files changed by a pull request with per-file line counts and patch excerpts. Use this before reviewing or replying to code-level PR feedback.",
		func(ctx context.Context, in githubPRFilesInput) (githubPRFilesOutput, error) {
			repo, err := normalizeRepo(in.Repo)
			if err != nil {
				return githubPRFilesOutput{Error: err.Error()}, nil
			}
			maxFiles := in.MaxFiles
			if maxFiles <= 0 {
				maxFiles = 100
			}
			if maxFiles > 300 {
				maxFiles = 300
			}
			includePatch := !in.StatOnly
			out := githubPRFilesOutput{}
			for page := 1; len(out.Files) < maxFiles && page <= 3; page++ {
				q := url.Values{"per_page": {"100"}, "page": {fmt.Sprint(page)}}
				var raw []struct {
					Filename         string `json:"filename"`
					PreviousFilename string `json:"previous_filename"`
					Status           string `json:"status"`
					Additions        int    `json:"additions"`
					Deletions        int    `json:"deletions"`
					Changes          int    `json:"changes"`
					Patch            string `json:"patch"`
				}
				path := fmt.Sprintf("/repos/%s/pulls/%d/files", repo, in.Number)
				if err := githubRequest(ctx, http.MethodGet, path, q, nil, &raw); err != nil {
					return githubPRFilesOutput{Error: err.Error()}, nil
				}
				if len(raw) == 0 {
					break
				}
				for _, f := range raw {
					if len(out.Files) >= maxFiles {
						out.Truncated = true
						break
					}
					item := githubPRFile{Filename: f.Filename, PreviousFilename: f.PreviousFilename, Status: f.Status, Additions: f.Additions, Deletions: f.Deletions, Changes: f.Changes}
					if includePatch && f.Patch != "" {
						item.Patch = truncateRunes(f.Patch, 1600)
						item.PatchTruncated = len([]rune(f.Patch)) > 1600
					}
					out.TotalAdditions += f.Additions
					out.TotalDeletions += f.Deletions
					out.Files = append(out.Files, item)
				}
				if len(raw) < 100 {
					break
				}
			}
			out.Count = len(out.Files)
			return out, nil
		})
	if err != nil {
		return err
	}
	r.AddTool(t)
	return nil
}

// ---------- github_pr_review_summary ----------

type githubPRReviewSummaryInput struct {
	Repo   string `json:"repo" jsonschema:"required,description=owner/name"`
	Number int    `json:"number" jsonschema:"required"`
}

type githubPRReview struct {
	Author      string `json:"author"`
	State       string `json:"state"`
	Body        string `json:"body,omitempty"`
	SubmittedAt string `json:"submitted_at,omitempty"`
}

type githubPRReviewPath struct {
	Path     string `json:"path"`
	Comments int    `json:"comments"`
}

type githubPRReviewSummaryOutput struct {
	Reviews          []githubPRReview     `json:"reviews"`
	Approved         int                  `json:"approved"`
	ChangesRequested int                  `json:"changes_requested"`
	Commented        int                  `json:"commented"`
	Dismissed        int                  `json:"dismissed"`
	Pending          int                  `json:"pending"`
	InlineComments   int                  `json:"inline_comments"`
	CommentedPaths   []githubPRReviewPath `json:"commented_paths,omitempty"`
	Error            string               `json:"error,omitempty"`
}

func registerGitHubPRReviewSummary(r *Registry) error {
	t, err := utils.InferTool("github_pr_review_summary",
		"Summarize human review state on a pull request: approvals, change requests, review bodies, inline comment count, and files receiving comments.",
		func(ctx context.Context, in githubPRReviewSummaryInput) (githubPRReviewSummaryOutput, error) {
			repo, err := normalizeRepo(in.Repo)
			if err != nil {
				return githubPRReviewSummaryOutput{Error: err.Error()}, nil
			}
			out := githubPRReviewSummaryOutput{}
			q := url.Values{"per_page": {"100"}}
			var reviews []struct {
				State       string `json:"state"`
				Body        string `json:"body"`
				SubmittedAt string `json:"submitted_at"`
				User        struct {
					Login string `json:"login"`
				} `json:"user"`
			}
			if err := githubRequest(ctx, http.MethodGet, fmt.Sprintf("/repos/%s/pulls/%d/reviews", repo, in.Number), q, nil, &reviews); err != nil {
				return githubPRReviewSummaryOutput{Error: err.Error()}, nil
			}
			for _, rv := range reviews {
				state := strings.ToUpper(rv.State)
				out.Reviews = append(out.Reviews, githubPRReview{Author: rv.User.Login, State: state, Body: truncateRunes(rv.Body, 1200), SubmittedAt: rv.SubmittedAt})
				switch state {
				case "APPROVED":
					out.Approved++
				case "CHANGES_REQUESTED":
					out.ChangesRequested++
				case "COMMENTED":
					out.Commented++
				case "DISMISSED":
					out.Dismissed++
				case "PENDING":
					out.Pending++
				}
			}
			var comments []struct {
				Path string `json:"path"`
			}
			if err := githubRequest(ctx, http.MethodGet, fmt.Sprintf("/repos/%s/pulls/%d/comments", repo, in.Number), q, nil, &comments); err != nil {
				return githubPRReviewSummaryOutput{Error: err.Error()}, nil
			}
			byPath := map[string]int{}
			for _, c := range comments {
				out.InlineComments++
				if c.Path != "" {
					byPath[c.Path]++
				}
			}
			for path, count := range byPath {
				out.CommentedPaths = append(out.CommentedPaths, githubPRReviewPath{Path: path, Comments: count})
			}
			return out, nil
		})
	if err != nil {
		return err
	}
	r.AddTool(t)
	return nil
}

// ---------- github_reply_pr_comment ----------

type githubReplyPRInput struct {
	Repo      string `json:"repo" jsonschema:"required,description=owner/name"`
	Number    int    `json:"number" jsonschema:"required"`
	Body      string `json:"body" jsonschema:"required"`
	CommentID int64  `json:"comment_id,omitempty" jsonschema:"description=ID of a review comment to reply to in-thread; omit to post a top-level conversation comment"`
}

type githubReplyPROutput struct {
	ID      int64  `json:"id"`
	HTMLURL string `json:"html_url"`
	Error   string `json:"error,omitempty"`
}

func registerGitHubReplyPR(r *Registry) error {
	t, err := utils.InferTool("github_reply_pr_comment",
		"Reply to a pull request: either in-thread to an inline review comment (pass comment_id) or as a top-level conversation comment.",
		func(ctx context.Context, in githubReplyPRInput) (githubReplyPROutput, error) {
			repo, err := normalizeRepo(in.Repo)
			if err != nil {
				return githubReplyPROutput{Error: err.Error()}, nil
			}
			var resp struct {
				ID      int64  `json:"id"`
				HTMLURL string `json:"html_url"`
			}
			if in.CommentID != 0 {
				path := fmt.Sprintf("/repos/%s/pulls/%d/comments/%d/replies", repo, in.Number, in.CommentID)
				if err := githubRequest(ctx, http.MethodPost, path, nil, map[string]any{"body": in.Body}, &resp); err != nil {
					return githubReplyPROutput{Error: err.Error()}, nil
				}
			} else {
				path := fmt.Sprintf("/repos/%s/issues/%d/comments", repo, in.Number)
				if err := githubRequest(ctx, http.MethodPost, path, nil, map[string]any{"body": in.Body}, &resp); err != nil {
					return githubReplyPROutput{Error: err.Error()}, nil
				}
			}
			return githubReplyPROutput{ID: resp.ID, HTMLURL: resp.HTMLURL}, nil
		})
	if err != nil {
		return err
	}
	r.AddTool(t)
	return nil
}

// ---------- github_actions_logs ----------

type githubActionsLogsInput struct {
	Repo    string `json:"repo" jsonschema:"required,description=owner/name"`
	CheckID int64  `json:"check_id" jsonschema:"required,description=check run id from github_pr_checks"`
	Tail    int    `json:"tail,omitempty" jsonschema:"description=how many lines from the end of the log to return (default 120\\, max 400)"`
}

type githubActionsLogsOutput struct {
	CheckID   int64  `json:"check_id"`
	Name      string `json:"name,omitempty"`
	LogTail   string `json:"log_tail"`
	Truncated bool   `json:"truncated"`
	Error     string `json:"error,omitempty"`
}

func registerGitHubActionsLogs(r *Registry) error {
	t, err := utils.InferTool("github_actions_logs",
		"Fetch the tail of a failing CI check's log so you can see the actual error. Pass check_id from github_pr_checks. The failing step and its error are usually in the final hundred lines.",
		func(ctx context.Context, in githubActionsLogsInput) (githubActionsLogsOutput, error) {
			repo, err := normalizeRepo(in.Repo)
			if err != nil {
				return githubActionsLogsOutput{Error: err.Error()}, nil
			}
			tail := in.Tail
			if tail <= 0 {
				tail = 120
			}
			if tail > 400 {
				tail = 400
			}
			// The check-run detail names the producing job in html_url (.../job/<id>).
			var run struct {
				Name    string `json:"name"`
				HTMLURL string `json:"html_url"`
			}
			if err := githubRequest(ctx, http.MethodGet, fmt.Sprintf("/repos/%s/check-runs/%d", repo, in.CheckID), nil, nil, &run); err != nil {
				return githubActionsLogsOutput{Error: err.Error()}, nil
			}
			out := githubActionsLogsOutput{CheckID: in.CheckID, Name: run.Name}
			jobID := jobIDFromHTMLURL(run.HTMLURL)
			if jobID == 0 {
				out.Error = "check run does not map to a GitHub Actions job"
				return out, nil
			}
			logText, err := githubJobLog(ctx, repo, jobID)
			if err != nil {
				out.Error = err.Error()
				return out, nil
			}
			logText = strings.ReplaceAll(logText, "\r\n", "\n")
			lines := strings.Split(logText, "\n")
			// Strip the runner's timestamps ("2026-11-30T21:50:21.2942587Z rest") for readability.
			for i, ln := range lines {
				if idx := strings.IndexByte(ln, ' '); idx > 0 && len(ln) > 28 && len(ln) > idx && ln[4] == '-' {
					lines[i] = ln[idx+1:]
				}
			}
			if len(lines) > tail {
				out.Truncated = true
				lines = lines[len(lines)-tail:]
			}
			out.LogTail = strings.Join(lines, "\n")
			return out, nil
		})
	if err != nil {
		return err
	}
	r.AddTool(t)
	return nil
}

func jobIDFromHTMLURL(u string) int64 {
	idx := strings.LastIndex(u, "/job/")
	if idx < 0 {
		return 0
	}
	var id int64
	for _, c := range u[idx+len("/job/"):] {
		if c < '0' || c > '9' {
			break
		}
		id = id*10 + int64(c-'0')
	}
	return id
}

// githubJobLog downloads a job log. The API answers with a redirect to a signed
// blob URL that needs no auth; Go's client drops the Authorization header on
// that cross-host redirect, which is exactly right here.
func githubJobLog(ctx context.Context, repo string, jobID int64) (string, error) {
	token := githubToken()
	if token == "" {
		return "", fmt.Errorf("github: no token — set GITHUB_TOKEN or GH_TOKEN")
	}
	u := strings.TrimRight(githubAPIBase, "/") + fmt.Sprintf("/repos/%s/actions/jobs/%d/logs", repo, jobID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return "", fmt.Errorf("github: log download HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return "", err
	}
	return string(data), nil
}
