package browsercontrol

// What the page sent and received, kept per page so the agent can answer "which address does this button call and
// what comes back" (browser_network). Only looking: nothing here changes a request. Headers that carry sign-in
// secrets and password fields in request bodies are never shown; the response bodies are, because the model is the
// company's own.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
)

const (
	maxNetEntries  = 400
	defaultNetRows = 30
	maxNetRows     = 100
	defaultBody    = 6000
	maxBodyChars   = 20000
	maxPostChars   = 4000
	maxRowURL      = 300
)

type netEntry struct {
	seq    int
	reqID  string
	method string
	url    string
	typ    string

	status       int
	mime         string
	started      float64 // browser timestamps, seconds
	ended        float64
	size         int64
	errText      string
	done         bool
	hasPost      bool
	postData     string
	reqHeaders   map[string]any
	respHeaders  map[string]any
	redirectedTo bool
}

// netLog is the recent requests of one page, oldest first.
type netLog struct {
	mu    sync.Mutex
	next  int
	order []*netEntry
	bySeq map[int]*netEntry
	byReq map[string]*netEntry // the latest request of each browser request id
}

func newNetLog() *netLog {
	return &netLog{next: 1, bySeq: map[int]*netEntry{}, byReq: map[string]*netEntry{}}
}

type netRedirect struct {
	status  int
	headers map[string]any
}

func (l *netLog) start(reqID, method, url, typ string, headers map[string]any, hasPost bool, post string, ts float64, redirect *netRedirect) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if redirect != nil {
		if prev := l.byReq[reqID]; prev != nil {
			prev.status, prev.respHeaders, prev.ended, prev.done, prev.redirectedTo = redirect.status, redirect.headers, ts, true, true
		}
	}
	e := &netEntry{seq: l.next, reqID: reqID, method: method, url: url, typ: typ, started: ts, reqHeaders: headers, hasPost: hasPost, postData: post}
	l.next++
	l.order = append(l.order, e)
	l.bySeq[e.seq] = e
	l.byReq[reqID] = e
	for len(l.order) > maxNetEntries {
		old := l.order[0]
		l.order = l.order[1:]
		delete(l.bySeq, old.seq)
		if l.byReq[old.reqID] == old {
			delete(l.byReq, old.reqID)
		}
	}
}

func (l *netLog) response(reqID string, status int, mime string, headers map[string]any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if e := l.byReq[reqID]; e != nil {
		e.status, e.mime, e.respHeaders = status, mime, headers
	}
}

func (l *netLog) finish(reqID string, ts float64, size int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if e := l.byReq[reqID]; e != nil {
		e.ended, e.size, e.done = ts, size, true
	}
}

func (l *netLog) fail(reqID string, ts float64, text string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if e := l.byReq[reqID]; e != nil {
		e.ended, e.errText, e.done = ts, strings.TrimPrefix(text, "net::"), true
	}
}

func (l *netLog) clear() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.order, l.bySeq, l.byReq = nil, map[int]*netEntry{}, map[string]*netEntry{}
}

// quiet kinds are hidden unless asked for: they are the bulk of a page's requests and not what a question about
// "the interface" is about.
var quietTypes = map[string]bool{"Image": true, "Font": true, "Stylesheet": true, "Media": true, "Manifest": true, "TextTrack": true, "Ping": true, "CSPViolationReport": true, "Preflight": true, "Script": true}

func (e *netEntry) row() NetworkRow {
	r := NetworkRow{ID: e.seq, Method: e.method, URL: clip(e.url, maxRowURL), Type: e.typ, Status: e.status, MIME: e.mime, Bytes: e.size, Error: e.errText, Pending: !e.done}
	if e.done && e.ended > e.started {
		r.Ms = int((e.ended - e.started) * 1000)
	}
	return r
}

func (l *netLog) list(filter string, all bool, limit int) (rows []NetworkRow, matching, recorded int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	filter = strings.ToLower(strings.TrimSpace(filter))
	var hit []*netEntry
	for _, e := range l.order {
		if !all && quietTypes[e.typ] {
			continue
		}
		if filter != "" && !strings.Contains(strings.ToLower(e.url), filter) && !strings.Contains(strings.ToLower(e.method), filter) {
			continue
		}
		hit = append(hit, e)
	}
	matching, recorded = len(hit), len(l.order)
	if len(hit) > limit {
		hit = hit[len(hit)-limit:]
	}
	for _, e := range hit {
		rows = append(rows, e.row())
	}
	return rows, matching, recorded
}

func (l *netLog) get(seq int) (netEntry, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	e := l.bySeq[seq]
	if e == nil {
		return netEntry{}, false
	}
	return *e, true
}

// ---- what the browser reports ----

func (c *Controller) recordNetwork(ev cdpEvent) {
	t := c.tabFor(ev.Session)
	if t == nil {
		return
	}
	switch ev.Method {
	case "Network.requestWillBeSent":
		var p struct {
			RequestID string  `json:"requestId"`
			Type      string  `json:"type"`
			Timestamp float64 `json:"timestamp"`
			Request   struct {
				URL         string         `json:"url"`
				Method      string         `json:"method"`
				Headers     map[string]any `json:"headers"`
				PostData    string         `json:"postData"`
				HasPostData bool           `json:"hasPostData"`
			} `json:"request"`
			Redirect *struct {
				Status  int            `json:"status"`
				Headers map[string]any `json:"headers"`
			} `json:"redirectResponse"`
		}
		if json.Unmarshal(ev.Params, &p) != nil {
			return
		}
		var red *netRedirect
		if p.Redirect != nil {
			red = &netRedirect{status: p.Redirect.Status, headers: p.Redirect.Headers}
		}
		t.net.start(p.RequestID, p.Request.Method, p.Request.URL, p.Type, p.Request.Headers, p.Request.HasPostData || p.Request.PostData != "", p.Request.PostData, p.Timestamp, red)
	case "Network.responseReceived":
		var p struct {
			RequestID string `json:"requestId"`
			Response  struct {
				Status   int            `json:"status"`
				MIMEType string         `json:"mimeType"`
				Headers  map[string]any `json:"headers"`
			} `json:"response"`
		}
		if json.Unmarshal(ev.Params, &p) == nil {
			t.net.response(p.RequestID, p.Response.Status, p.Response.MIMEType, p.Response.Headers)
		}
	case "Network.loadingFinished":
		var p struct {
			RequestID         string  `json:"requestId"`
			Timestamp         float64 `json:"timestamp"`
			EncodedDataLength float64 `json:"encodedDataLength"`
		}
		if json.Unmarshal(ev.Params, &p) == nil {
			t.net.finish(p.RequestID, p.Timestamp, int64(p.EncodedDataLength))
		}
	case "Network.loadingFailed":
		var p struct {
			RequestID string  `json:"requestId"`
			Timestamp float64 `json:"timestamp"`
			ErrorText string  `json:"errorText"`
		}
		if json.Unmarshal(ev.Params, &p) == nil {
			t.net.fail(p.RequestID, p.Timestamp, p.ErrorText)
		}
	}
}

// ---- what the agent asks ----

// NetworkQuery selects what Network returns. ID 0 lists requests; otherwise it describes that one.
type NetworkQuery struct {
	ID       int
	Filter   string // part of the address (or the method)
	All      bool   // include images, fonts, styles and scripts
	Limit    int
	MaxChars int  // body length for one request
	Clear    bool // forget what has been recorded once this answer is built
}

type NetworkRow struct {
	ID      int    `json:"id"`
	Method  string `json:"method"`
	URL     string `json:"url"`
	Type    string `json:"type,omitempty"`
	Status  int    `json:"status,omitempty"`
	MIME    string `json:"mime,omitempty"`
	Ms      int    `json:"ms,omitempty"`
	Bytes   int64  `json:"bytes,omitempty"`
	Error   string `json:"error,omitempty"`
	Pending bool   `json:"pending,omitempty"`
}

type NetworkDetail struct {
	NetworkRow
	RequestHeaders  map[string]string `json:"request_headers,omitempty"`
	PostData        string            `json:"post_data,omitempty"`
	ResponseHeaders map[string]string `json:"response_headers,omitempty"`
	Body            string            `json:"body,omitempty"`
	BodyTruncated   bool              `json:"body_truncated,omitempty"`
	BodyNote        string            `json:"body_note,omitempty"`
}

type NetworkResult struct {
	Message  string
	Recorded int
	Requests []NetworkRow
	Detail   *NetworkDetail
}

// Network reports the requests the current page made. It never starts a browser.
func (c *Controller) Network(ctx context.Context, q NetworkQuery) (*NetworkResult, error) {
	var res *NetworkResult
	_, err := c.run(ctx, false, func(ctx context.Context, t *tab) (*Outcome, error) {
		var err error
		res, err = c.networkOf(ctx, t, q)
		return &Outcome{}, err
	})
	return res, err
}

func (c *Controller) networkOf(ctx context.Context, t *tab, q NetworkQuery) (*NetworkResult, error) {
	if q.ID > 0 {
		e, ok := t.net.get(q.ID)
		if !ok {
			return nil, fmt.Errorf("request %d is not in the log (it may be older than the last %d, or cleared): list the requests again", q.ID, maxNetEntries)
		}
		d := c.describe(ctx, t, e, q.MaxChars)
		if q.Clear {
			t.net.clear()
		}
		return &NetworkResult{Message: "Details of one request.", Recorded: 1, Detail: &d}, nil
	}
	limit := q.Limit
	if limit <= 0 {
		limit = defaultNetRows
	}
	if limit > maxNetRows {
		limit = maxNetRows
	}
	rows, matching, recorded := t.net.list(q.Filter, q.All, limit)
	msg := fmt.Sprintf("Showing the latest %d of %d matching requests (%d recorded). Pass id for one request's headers, data sent and the response.", len(rows), matching, recorded)
	if !q.All {
		msg += " Images, fonts, styles and scripts are hidden; pass all=true to include them."
	}
	if recorded == 0 {
		msg = "Nothing recorded yet: the page has made no requests since the log was last cleared."
	}
	if q.Clear {
		t.net.clear()
		msg += " The log was cleared; the next call shows only what happens from now on."
	}
	return &NetworkResult{Message: msg, Recorded: recorded, Requests: rows}, nil
}

func (c *Controller) describe(ctx context.Context, t *tab, e netEntry, maxChars int) NetworkDetail {
	d := NetworkDetail{NetworkRow: e.row(), RequestHeaders: redactHeaders(e.reqHeaders), ResponseHeaders: redactHeaders(e.respHeaders)}
	conn := c.connOrNil()
	post := e.postData
	if post == "" && e.hasPost && conn != nil {
		var r struct {
			PostData string `json:"postData"`
		}
		if conn.call(ctx, t.session, "Network.getRequestPostData", map[string]any{"requestId": e.reqID}, &r) == nil {
			post = r.PostData
		}
	}
	d.PostData = clip(redactSecrets(post), maxPostChars)
	switch {
	case e.redirectedTo:
		d.BodyNote = "this request was redirected; it has no body of its own"
	case !e.done:
		d.BodyNote = "the request has not finished yet; ask again in a moment"
	case e.errText != "":
		d.BodyNote = "the request failed: " + e.errText
	case e.method == "OPTIONS" || e.status == 204 || e.status == 304:
		d.BodyNote = "no body"
	case conn == nil:
		d.BodyNote = "the browser is not connected"
	default:
		d.Body, d.BodyTruncated, d.BodyNote = c.responseBody(ctx, conn, t, e, maxChars)
	}
	return d
}

func (c *Controller) responseBody(ctx context.Context, conn *cdpConn, t *tab, e netEntry, maxChars int) (body string, truncated bool, note string) {
	if !isTextMIME(e.mime) {
		return "", false, fmt.Sprintf("not shown: a %s response (%d bytes)", orUnknown(e.mime), e.size)
	}
	var r struct {
		Body          string `json:"body"`
		Base64Encoded bool   `json:"base64Encoded"`
	}
	if err := conn.call(ctx, t.session, "Network.getResponseBody", map[string]any{"requestId": e.reqID}, &r); err != nil {
		if errors.Is(err, errConnClosed) {
			return "", false, "the browser is not connected"
		}
		return "", false, "the browser no longer holds this response (the page has probably moved on)"
	}
	text := r.Body
	if r.Base64Encoded {
		raw, err := base64.StdEncoding.DecodeString(r.Body)
		if err != nil {
			return "", false, "the response could not be decoded"
		}
		text = string(raw)
	}
	limit := maxChars
	if limit <= 0 {
		limit = defaultBody
	}
	if limit > maxBodyChars {
		limit = maxBodyChars
	}
	runes := []rune(text)
	if len(runes) > limit {
		return string(runes[:limit]), true, fmt.Sprintf("cut after %d of %d characters; pass max_chars (up to %d) for more", limit, len(runes), maxBodyChars)
	}
	return text, false, ""
}

func orUnknown(s string) string {
	if s == "" {
		return "unknown-type"
	}
	return s
}

func isTextMIME(m string) bool {
	m = strings.ToLower(m)
	if m == "" {
		return true // the browser did not say; the body is tried
	}
	if strings.HasPrefix(m, "text/") {
		return true
	}
	for _, k := range []string{"json", "xml", "javascript", "ecmascript", "x-www-form-urlencoded", "html", "svg", "csv", "graphql"} {
		if strings.Contains(m, k) {
			return true
		}
	}
	return false
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// redactHeaders hides the value of anything that carries a sign-in (cookies, authorization, tokens): the agent can
// see that the header is there, not what it holds.
func redactHeaders(h map[string]any) map[string]string {
	if len(h) == 0 {
		return nil
	}
	out := make(map[string]string, len(h))
	keys := make([]string, 0, len(h))
	for k := range h {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		low := strings.ToLower(k)
		if strings.Contains(low, "cookie") || strings.Contains(low, "auth") || strings.Contains(low, "token") || strings.Contains(low, "secret") || strings.Contains(low, "password") {
			out[k] = "[hidden]"
			continue
		}
		out[k] = fmt.Sprint(h[k])
	}
	return out
}

var secretField = regexp.MustCompile(`(?i)("?(?:pass(?:word|wd)?|pwd|secret)[A-Za-z_]*"?\s*[:=]\s*)("(?:[^"\\]|\\.)*"|[^&\s,}]*)`)

// redactSecrets hides the value of password-like fields in a request body (a form or JSON).
func redactSecrets(s string) string {
	if s == "" {
		return s
	}
	return secretField.ReplaceAllStringFunc(s, func(m string) string {
		sub := secretField.FindStringSubmatch(m)
		if strings.HasPrefix(sub[2], `"`) {
			return sub[1] + `"[hidden]"`
		}
		return sub[1] + "[hidden]"
	})
}
