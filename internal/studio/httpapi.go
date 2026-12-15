package studio

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

//go:embed ui/index.html
var indexHTML []byte

// Server is the studio's own HTTP face: a JSON API plus a one-page review UI. It is a "process app" in
// AgentGo's sense: a separate program that AgentGo (or a person's browser) talks to over HTTP, so the UI can
// change without rebuilding AgentGo and AgentGo's agents can drive the same endpoints as actions.
type Server struct {
	H *Host

	queue chan string
	mu    sync.Mutex
	known map[string]bool // run ids queued or running right now
}

// NewServer builds the server and starts one worker. One worker is deliberate: the video account renders one
// clip at a time, so two parallel runs would only race for it.
func NewServer(ctx context.Context, h *Host) *Server {
	s := &Server{H: h, queue: make(chan string, 256), known: map[string]bool{}}
	go s.work(ctx)
	return s
}

func (s *Server) work(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case id := <-s.queue:
			if _, err := s.H.Execute(ctx, id); err != nil {
				s.H.d.logf("run %s: %v", id, err)
			}
			s.mu.Lock()
			delete(s.known, id)
			s.mu.Unlock()
		}
	}
}

// enqueue puts a run in line once; asking twice while it is queued or running is not an error.
func (s *Server) enqueue(id string) {
	s.mu.Lock()
	if s.known[id] {
		s.mu.Unlock()
		return
	}
	s.known[id] = true
	s.mu.Unlock()
	s.queue <- id
}

// Handler returns the routes. Bind it to 127.0.0.1 only: it can spend money and move files.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 200, map[string]any{"ok": true}) })
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(indexHTML)
	})
	mux.HandleFunc("GET /api/runs", func(w http.ResponseWriter, _ *http.Request) {
		runs := s.H.ListRuns()
		if runs == nil {
			runs = []RunState{}
		}
		writeJSON(w, 200, runs)
	})
	mux.HandleFunc("GET /api/runs/{id}", s.getRun)
	mux.HandleFunc("POST /api/runs", s.postRun)
	mux.HandleFunc("POST /api/runs/{id}/retry", s.retryRun)
	mux.HandleFunc("POST /api/runs/{id}/answer", s.answerRun)
	// Static-path forms for callers that cannot fill a path template (AgentGo process-app actions take a fixed
	// path and a JSON body). Answering is deliberately not offered here: a sign-off is a person's, made in the UI.
	mux.HandleFunc("POST /api/get", s.byBody(s.doGet))
	mux.HandleFunc("POST /api/retry", s.byBody(s.doRetry))
	mux.HandleFunc("POST /api/submit", s.postRun)
	mux.HandleFunc("GET /media", s.media)
	return mux
}

// byBody adapts a handler that needs a run id to one that reads {"run_id": "..."} from the body.
func (s *Server) byBody(f func(http.ResponseWriter, string)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			RunID string `json:"run_id"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&in); err != nil || in.RunID == "" {
			fail(w, 400, fmt.Errorf("body must be {\"run_id\": \"...\"}"))
			return
		}
		f(w, in.RunID)
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, code int, err error) {
	writeJSON(w, code, map[string]any{"error": err.Error()})
}

// runView is a run plus the files a reviewer wants to look at, as URLs the page can load.
type runView struct {
	RunState
	ClipURL  string `json:"clip_url,omitempty"`
	SheetURL string `json:"sheet_url,omitempty"`
}

func mediaURL(p string) string { return "/media?path=" + url.QueryEscape(p) }

func (s *Server) view(st RunState) runView {
	v := runView{RunState: st}
	t, err := ParseTicket(st.Ticket)
	if err != nil {
		return v
	}
	job, err := s.H.d.jobFor(t)
	if err != nil {
		return v // no finished clip yet
	}
	if fileExists(job.ClipPath) {
		v.ClipURL = mediaURL(job.ClipPath)
	}
	if sheet := filepath.Join(s.H.d.Cfg.qcDir(t.Project, job.Key), "sheet.jpg"); fileExists(sheet) {
		v.SheetURL = mediaURL(sheet)
	}
	return v
}

func fileExists(p string) bool { st, err := os.Stat(p); return err == nil && !st.IsDir() }

func (s *Server) getRun(w http.ResponseWriter, r *http.Request) { s.doGet(w, r.PathValue("id")) }

func (s *Server) doGet(w http.ResponseWriter, id string) {
	st, err := s.H.LoadRun(id)
	if err != nil {
		fail(w, 404, err)
		return
	}
	writeJSON(w, 200, s.view(st))
}

func (s *Server) postRun(w http.ResponseWriter, r *http.Request) {
	var in struct {
		RunID  string          `json:"run_id"`
		Ticket json.RawMessage `json:"ticket"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil {
		fail(w, 400, err)
		return
	}
	st, err := s.H.Prepare(in.RunID, string(in.Ticket))
	if err != nil {
		fail(w, 400, err)
		return
	}
	s.enqueue(st.RunID)
	writeJSON(w, 202, st)
}

func (s *Server) retryRun(w http.ResponseWriter, r *http.Request) { s.doRetry(w, r.PathValue("id")) }

func (s *Server) doRetry(w http.ResponseWriter, id string) {
	st, err := s.H.LoadRun(id)
	if err != nil {
		fail(w, 404, err)
		return
	}
	if st.Status != "interrupted" && st.Status != "failed" {
		fail(w, 409, fmt.Errorf("run %s is %s; only interrupted or failed runs can be retried", id, st.Status))
		return
	}
	s.enqueue(id)
	writeJSON(w, 202, st)
}

// answerRun records a person's decision. A name is required here: the log must say who signed off.
func (s *Server) answerRun(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Decision string `json:"decision"`
		By       string `json:"by"`
		Reason   string `json:"reason"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&in); err != nil {
		fail(w, 400, err)
		return
	}
	if strings.TrimSpace(in.By) == "" {
		fail(w, 400, fmt.Errorf("by (who is answering) is required"))
		return
	}
	if in.Decision != "approve" && in.Decision != "reject" {
		fail(w, 400, fmt.Errorf("decision must be approve or reject"))
		return
	}
	b, _ := json.Marshal(in)
	st, err := s.H.Resume(r.Context(), r.PathValue("id"), string(b))
	if err != nil {
		fail(w, 409, err)
		return
	}
	writeJSON(w, 200, s.view(st))
}

// media serves a file, but only from inside the studio root: the UI never needs anything else, and a path
// parameter must not turn the server into a way to read the rest of the disk.
func (s *Server) media(w http.ResponseWriter, r *http.Request) {
	p := filepath.Clean(r.URL.Query().Get("path"))
	root, err := filepath.Abs(s.H.d.Cfg.Root)
	if err != nil {
		fail(w, 500, err)
		return
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		fail(w, 400, err)
		return
	}
	rel, err := filepath.Rel(root, abs)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		fail(w, 403, fmt.Errorf("outside the studio folder"))
		return
	}
	switch strings.ToLower(filepath.Ext(abs)) {
	case ".mp4", ".jpg", ".jpeg", ".png":
	default:
		fail(w, 403, fmt.Errorf("only video and image files are served"))
		return
	}
	http.ServeFile(w, r, abs)
}
