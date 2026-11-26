package apps

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// VerifyProcessApp checks a running process app against what it declared and against the aap/1 protocol.
//
// It exists because "it starts" is not "an agent can use it": an app can answer its health check and still
// list actions the declaration does not know (which the invoker then refuses), declare a send as a read
// (which the approval layer then lets through), or reject a malformed request one field at a time (which
// costs the caller a round trip per mistake). Those are found here, with the fix named, before the app is
// handed to anyone who has to live with them.
//
// What it will not do is make a real change. The probes it sends are ones the protocol guarantees never
// reach a handler (an unknown field is refused first), the previews are dry runs, and a read is a read. It
// only sends probes to an app that says it speaks aap/1: for any other program it cannot know that an
// unrecognised request is refused rather than acted on, so it checks reachability and the declaration and
// says what it skipped.

// VerifyLevel is the outcome of one check.
type VerifyLevel string

const (
	VerifyPass VerifyLevel = "pass"
	VerifyFail VerifyLevel = "fail"
	VerifyWarn VerifyLevel = "warn"
	VerifySkip VerifyLevel = "skip"
)

// VerifyCheck is one thing that was looked at.
type VerifyCheck struct {
	ID     string      `json:"id"`
	Level  VerifyLevel `json:"level"`
	What   string      `json:"what"`
	Detail string      `json:"detail,omitempty"`
	// Fix says what to change. It is only set when something is wrong, and it names the change.
	Fix string `json:"fix,omitempty"`
}

// VerifyReport is everything a verification found.
type VerifyReport struct {
	App     string        `json:"app"`
	OK      bool          `json:"ok"`
	Passed  int           `json:"passed"`
	Failed  int           `json:"failed"`
	Warned  int           `json:"warned"`
	Skipped int           `json:"skipped"`
	Checks  []VerifyCheck `json:"checks"`
	Summary string        `json:"summary"`
}

// VerifyOptions tune a verification.
type VerifyOptions struct {
	// Client is used for every request; nil means a client with a short timeout.
	Client *http.Client
	// DataDir is the folder the app keeps audit.jsonl in. Empty skips the audit check.
	DataDir string
}

const aapProtocol = "aap/1"

type verifier struct {
	app    InnerApp
	cfg    ProcessConfig
	base   string
	client *http.Client
	report VerifyReport
	// posts counts the requests with a body this verification sent, to reconcile with the audit trail.
	posts int
}

type reply struct {
	status int
	body   []byte
	obj    map[string]any
	err    error
}

// VerifyProcessApp runs the checks; see the comment above for what it does and does not do.
func VerifyProcessApp(ctx context.Context, app InnerApp, opts VerifyOptions) VerifyReport {
	v := &verifier{app: app, report: VerifyReport{App: app.Name}, client: opts.Client}
	if v.client == nil {
		v.client = &http.Client{Timeout: 10 * time.Second}
	}
	cfg, base, err := processConfigOf(app)
	if err != nil {
		v.add("config", VerifyFail, "the app's process configuration is usable", err.Error(), "fix agentgo-app.json and register the app again")
		return v.finish()
	}
	v.cfg, v.base = cfg, strings.TrimRight(base, "/")

	probe := v.cfg.Health
	if probe == "" {
		probe = v.cfg.Discover
	}
	if probe == "" {
		probe = "/"
	}
	r := v.get(ctx, probe)
	if r.err != nil || r.status < 200 || r.status >= 300 {
		v.add("reachable", VerifyFail, "the app answers at "+v.base+probe, describeReply(r), "start it with start_process_app and read its log if it does not come up")
		return v.finish()
	}
	v.add("reachable", VerifyPass, "the app answers at "+v.base+probe, "", "")

	disc := v.discover(ctx)
	v.declaration()
	if disc == nil {
		return v.finish()
	}
	v.diff(disc)
	v.consequences(disc)
	if disc.protocol != aapProtocol {
		v.add("protocol", VerifySkip, "request validation, previews and idempotency are checked",
			fmt.Sprintf("discover reports protocol %q, not %q, so no probe was sent: an unrecognised request might be acted on by a program that does not promise to refuse it", disc.protocol, aapProtocol), "")
		return v.finish()
	}
	auditBefore := auditLines(opts.DataDir)
	v.probes(ctx, disc)
	v.previews(ctx, disc)
	v.reads(ctx, disc)
	v.audit(opts.DataDir, auditBefore)
	return v.finish()
}

// ---- discovery ------------------------------------------------------------------------------------

type discoveredAction struct {
	name     string
	mutating *bool
	readOnly *bool
	risk     string
	example  map[string]any
	fields   map[string]any
}

type discovery struct {
	protocol string
	actions  []discoveredAction
}

func (v *verifier) discover(ctx context.Context) *discovery {
	if v.cfg.Discover == "" {
		v.add("discover", VerifyWarn, "the app describes itself", "no discover endpoint is declared, so a caller has to guess the actions and their fields", "declare \"discover\": \"/api/discover\" and serve it")
		return nil
	}
	r := v.get(ctx, v.cfg.Discover)
	if r.err != nil || r.status != http.StatusOK || r.obj == nil {
		v.add("discover", VerifyFail, "the app describes itself at "+v.cfg.Discover, describeReply(r), "serve a JSON object with an \"actions\" list at the discover path")
		return nil
	}
	list, _ := r.obj["actions"].([]any)
	d := &discovery{}
	d.protocol, _ = r.obj["protocol"].(string)
	for _, item := range list {
		m, _ := item.(map[string]any)
		name, _ := m["name"].(string)
		if name == "" {
			continue
		}
		a := discoveredAction{name: name}
		if b, ok := m["mutating"].(bool); ok {
			a.mutating = &b
		}
		if b, ok := m["read_only"].(bool); ok {
			a.readOnly = &b
		}
		a.risk, _ = m["risk"].(string)
		a.example, _ = m["example"].(map[string]any)
		a.fields, _ = m["fields"].(map[string]any)
		d.actions = append(d.actions, a)
	}
	if len(d.actions) == 0 {
		v.add("discover", VerifyFail, "the app describes itself at "+v.cfg.Discover, "the answer lists no actions", "list every action under \"actions\", each with at least a name")
		return nil
	}
	v.add("discover", VerifyPass, "the app describes itself at "+v.cfg.Discover, fmt.Sprintf("%d actions, protocol %q", len(d.actions), d.protocol), "")
	return d
}

// ---- the declaration on its own -------------------------------------------------------------------

func (v *verifier) declaration() {
	var missing []string
	for name, a := range v.cfg.Actions {
		if strings.TrimSpace(a.Description) == "" {
			missing = append(missing, name)
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		v.add("descriptions", VerifyWarn, "every declared action says what it does", "no description: "+strings.Join(missing, ", "),
			"give each action a description; it is what a model reads to choose between them")
	} else if len(v.cfg.Actions) > 0 {
		v.add("descriptions", VerifyPass, "every declared action says what it does", "", "")
	}
	if _, ok := ProcessStartOf(v.app); !ok {
		v.add("start", VerifyWarn, "the declaration says how to start the program", "no start command, so this runtime can only use the app while something else keeps it running",
			"add \"start\": {\"command\": [\"python\", \"server.py\"]} to agentgo-app.json")
	} else {
		v.add("start", VerifyPass, "the declaration says how to start the program", "", "")
	}
}

// diff compares what is declared with what is served, in both directions: an action served but not
// declared cannot be reached (the invoker refuses what the declaration does not list), and one declared
// but not served fails every call.
func (v *verifier) diff(d *discovery) {
	served := map[string]bool{}
	for _, a := range d.actions {
		served[a.name] = true
	}
	var notServed, notDeclared []string
	for name := range v.cfg.Actions {
		if !served[name] {
			notServed = append(notServed, name)
		}
	}
	for name := range served {
		if _, ok := v.cfg.Actions[name]; !ok {
			notDeclared = append(notDeclared, name)
		}
	}
	sort.Strings(notServed)
	sort.Strings(notDeclared)
	if len(notServed) == 0 && len(notDeclared) == 0 {
		v.add("declared_vs_served", VerifyPass, "the declaration and the running app list the same actions", strconv.Itoa(len(served))+" actions", "")
		return
	}
	var parts []string
	if len(notServed) > 0 {
		parts = append(parts, "declared but not served (every call fails): "+strings.Join(notServed, ", "))
	}
	if len(notDeclared) > 0 {
		parts = append(parts, "served but not declared (the agent cannot reach them): "+strings.Join(notDeclared, ", "))
	}
	v.add("declared_vs_served", VerifyFail, "the declaration and the running app list the same actions", strings.Join(parts, "; "),
		"restart the app with start_process_app (restart: true), which rewrites the declaration from the handlers (`python server.py --sync-declaration` does the same by hand), then verify again")
}

// consequences checks that what the app says about an action and what the declaration says agree on the
// one thing the approval layer acts on: whether it changes something, and how badly.
func (v *verifier) consequences(d *discovery) {
	var bad, over []string
	for _, a := range d.actions {
		decl, ok := v.cfg.Actions[a.name]
		if !ok {
			continue
		}
		appMutating := a.mutating != nil && *a.mutating
		if appMutating && !decl.EffectiveMutating() {
			bad = append(bad, a.name+" (the app says it changes something, the declaration says it only reads)")
		}
		if rank(a.risk) > rank(decl.EffectiveRisk()) {
			bad = append(bad, fmt.Sprintf("%s (the app says risk %s, the declaration %s)", a.name, a.risk, decl.EffectiveRisk()))
		}
		if !appMutating && a.mutating != nil && decl.EffectiveMutating() {
			over = append(over, a.name)
		}
	}
	switch {
	case len(bad) > 0:
		v.add("consequences_agree", VerifyFail, "the declaration is not softer than the app about what an action does", strings.Join(bad, "; "),
			"mark the action mutating with its real risk in agentgo-app.json (or regenerate it with --sync-declaration); an understated declaration means nobody is asked before it runs")
	case len(over) > 0:
		v.add("consequences_agree", VerifyWarn, "the declaration is not softer than the app about what an action does",
			"declared as changing something although the app calls it read-only: "+strings.Join(over, ", "), "add \"read_only\": true to those actions so they are not asked about")
	default:
		v.add("consequences_agree", VerifyPass, "the declaration is not softer than the app about what an action does", "", "")
	}
}

func rank(risk string) int {
	switch strings.ToLower(strings.TrimSpace(risk)) {
	case "low":
		return 1
	case "medium":
		return 2
	case "high":
		return 3
	case "critical":
		return 4
	}
	return 0
}

// ---- probes, previews, reads (aap/1 only) ---------------------------------------------------------

const probeField = "__verify_probe__"

// probes sends each action a request that names a field it does not have. The protocol refuses that
// before any handler runs, so it is safe to send, and the refusal has to list everything wrong at once:
// the unknown field and every missing required field, in one answer.
func (v *verifier) probes(ctx context.Context, d *discovery) {
	var notRefused, notAggregated []string
	probed := 0
	for _, a := range d.actions {
		decl, ok := v.cfg.Actions[a.name]
		if !ok || !strings.EqualFold(decl.Method, http.MethodPost) {
			continue
		}
		probed++
		r := v.post(ctx, decl.Path, map[string]any{probeField: true})
		codes := errorCodes(r.obj)
		if r.status != http.StatusBadRequest || !codes[probeField]["unknown_field"] {
			notRefused = append(notRefused, fmt.Sprintf("%s (%s)", a.name, describeReply(r)))
			continue
		}
		var missing []string
		for field, spec := range a.fields {
			if m, _ := spec.(map[string]any); m != nil {
				if req, _ := m["required"].(bool); req && !codes[field]["required"] {
					missing = append(missing, field)
				}
			}
		}
		if a.mutating != nil && *a.mutating && !codes["id"]["required"] {
			missing = append(missing, "id")
		}
		if len(missing) > 0 {
			sort.Strings(missing)
			notAggregated = append(notAggregated, a.name+" (did not also report missing: "+strings.Join(missing, ", ")+")")
		}
	}
	if probed == 0 {
		v.add("validation", VerifySkip, "a request with an unknown field is refused", "no POST actions", "")
		return
	}
	if len(notRefused) > 0 {
		v.add("validation", VerifyFail, "a request with an unknown field is refused with HTTP 400 and a code \"unknown_field\"",
			strings.Join(notRefused, "; "), "build the app on aap_kit.py so every action validates before its handler runs; a typo in a field name must not be silently ignored")
	} else {
		v.add("validation", VerifyPass, "a request with an unknown field is refused with HTTP 400 and a code \"unknown_field\"", fmt.Sprintf("%d actions", probed), "")
	}
	if len(notAggregated) > 0 {
		v.add("aggregated_errors", VerifyFail, "one refusal lists every problem with the request", strings.Join(notAggregated, "; "),
			"collect all errors before answering; a caller that is told one problem per round trip needs one round trip per mistake")
	} else if len(notRefused) == 0 {
		v.add("aggregated_errors", VerifyPass, "one refusal lists every problem with the request", "", "")
	}
}

// notThereYet recognises a refusal that only says what the request points at does not exist: every error
// carries a code that is not_found or ends in _not_found (file_not_found, task_not_found). A verification
// runs on an app that holds no data yet, so an example that names an id or a file gets exactly this answer,
// and it says nothing against the app. Any other refusal of the app's own example does. It returns the first
// error as "code: message".
func notThereYet(r reply) (string, bool) {
	if r.status != http.StatusBadRequest && r.status != http.StatusNotFound {
		return "", false
	}
	if ok, _ := r.obj["ok"].(bool); ok {
		return "", false
	}
	list, _ := r.obj["errors"].([]any)
	if len(list) == 0 {
		return "", false
	}
	first := ""
	for _, item := range list {
		m, _ := item.(map[string]any)
		code, _ := m["code"].(string)
		if code != "not_found" && !strings.HasSuffix(code, "_not_found") {
			return "", false
		}
		if first == "" {
			first = code
			if msg, _ := m["message"].(string); msg != "" {
				first += ": " + msg
			}
		}
	}
	return first, true
}

// previews runs each mutating action as a dry run with its own example. The example comes from the app,
// so the check is that the app's own idea of a valid request is accepted and previewed, not acted on.
// An example that names something that does not exist yet (see notThereYet) is not exercised, not failed.
func (v *verifier) previews(ctx context.Context, d *discovery) {
	var failed, absent, noExample, noParam []string
	ran := 0
	for _, a := range d.actions {
		decl, ok := v.cfg.Actions[a.name]
		if !ok || !decl.EffectiveMutating() || !strings.EqualFold(decl.Method, http.MethodPost) {
			continue
		}
		if decl.DryRunParam == "" {
			noParam = append(noParam, a.name)
			continue
		}
		if a.example == nil {
			noExample = append(noExample, a.name)
			continue
		}
		if decl.DryRunParam != "dry_run" {
			// aap/1 spells it dry_run and echoes it under that name; an app that declares another
			// word is describing a different protocol from the one it just claimed to speak.
			noParam = append(noParam, a.name+" (declared as "+strconv.Quote(decl.DryRunParam)+", aap/1 uses \"dry_run\")")
			continue
		}
		body := map[string]any{}
		for k, val := range a.example {
			body[k] = val
		}
		body["dry_run"] = true
		body["id"] = "verify-" + strconv.FormatInt(time.Now().UnixNano(), 36)
		ran++
		r := v.post(ctx, decl.Path, body)
		ok1, _ := r.obj["ok"].(bool)
		dry, _ := r.obj["dry_run"].(bool)
		replayed, _ := r.obj["replayed"].(bool)
		if why, gone := notThereYet(r); gone {
			absent = append(absent, fmt.Sprintf("%s (%s)", a.name, why))
			continue
		}
		switch {
		case r.status != http.StatusOK || !ok1:
			failed = append(failed, fmt.Sprintf("%s (%s)", a.name, describeReply(r)))
		case !dry:
			failed = append(failed, a.name+" (the answer does not say it was a preview; it may have really run)")
		case replayed:
			failed = append(failed, a.name+" (a preview was stored for replay)")
		}
	}
	const previewWhat = "a mutating action can be previewed with its own example"
	switch {
	case len(failed) > 0:
		v.add("dry_run", VerifyFail, previewWhat, strings.Join(failed, "; "),
			"make the handler honour ctx.dry_run: work out and return what would happen, change nothing; and make the example a valid request")
	case ran > 0 && len(absent) == ran:
		v.add("dry_run", VerifySkip, previewWhat,
			"no preview was exercised, every example points at something that does not exist yet: "+strings.Join(absent, "; "), "")
	case ran > 0:
		note := fmt.Sprintf("%d actions", ran)
		if len(absent) > 0 {
			note += "; not exercised, the example points at something that does not exist yet: " + strings.Join(absent, "; ")
		}
		v.add("dry_run", VerifyPass, previewWhat, note, "")
	}
	if len(noParam) > 0 {
		v.add("dry_run_declared", VerifyWarn, "a mutating action declares how to preview it", strings.Join(noParam, ", "),
			"add \"dry_run_param\": \"dry_run\" to those actions, and support it in the handler")
	}
	if len(noExample) > 0 {
		v.add("examples", VerifyWarn, "a mutating action shows a valid example request", strings.Join(noExample, ", "),
			"pass example={...} to @app.action; without it a caller cannot be previewed and has to guess the shape")
	}
}

// reads calls each read-only action with its example (or an empty body). A read is the one kind of call
// that can be made without asking anyone, so it is the one a verification may make for real.
func (v *verifier) reads(ctx context.Context, d *discovery) {
	var failed, absent []string
	ran := 0
	for _, a := range d.actions {
		decl, ok := v.cfg.Actions[a.name]
		if !ok || decl.EffectiveMutating() {
			continue
		}
		var r reply
		if strings.EqualFold(decl.Method, http.MethodGet) {
			r = v.get(ctx, decl.Path)
		} else {
			body := map[string]any{}
			for k, val := range a.example {
				body[k] = val
			}
			r = v.post(ctx, decl.Path, body)
		}
		ran++
		if why, gone := notThereYet(r); gone {
			absent = append(absent, fmt.Sprintf("%s (%s)", a.name, why))
			continue
		}
		if r.status != http.StatusOK {
			failed = append(failed, fmt.Sprintf("%s (%s)", a.name, describeReply(r)))
		}
	}
	const readsWhat = "a read-only action answers its example"
	switch {
	case len(failed) > 0:
		v.add("reads", VerifyFail, readsWhat, strings.Join(failed, "; "),
			"fix the handler, or give the action an example whose fields it accepts")
	case ran > 0 && len(absent) == ran:
		v.add("reads", VerifySkip, readsWhat,
			"nothing was read, every example points at something that does not exist yet: "+strings.Join(absent, "; "), "")
	case ran > 0:
		note := fmt.Sprintf("%d actions", ran)
		if len(absent) > 0 {
			note += "; not exercised, the example points at something that does not exist yet: " + strings.Join(absent, "; ")
		}
		v.add("reads", VerifyPass, readsWhat, note, "")
	}
}

// audit reconciles the trail with the calls this verification made. It knows how many requests it sent, so
// it can say whether the app recorded all of them: a trail that only holds the refusals (because the
// handler's own successes were forgotten) looks healthy to a check that merely asks whether the file has
// anything in it.
func (v *verifier) audit(dataDir string, before int) {
	if dataDir == "" {
		return
	}
	path := filepath.Join(dataDir, "audit.jsonl")
	appended := auditLines(dataDir) - before
	if appended < v.posts {
		v.add("audit", VerifyWarn, "every call leaves a line in audit.jsonl",
			fmt.Sprintf("%d requests were sent, %d lines were recorded at %s", v.posts, max(appended, 0), path),
			"record every call - successes, previews and refusals; without a complete trail nobody can say afterwards what was sent")
		return
	}
	v.add("audit", VerifyPass, "every call leaves a line in audit.jsonl", fmt.Sprintf("%d requests, %d lines", v.posts, appended), "")
}

// auditLines counts the lines in a data folder's audit.jsonl; a missing file has none.
func auditLines(dataDir string) int {
	if dataDir == "" {
		return 0
	}
	data, err := os.ReadFile(filepath.Join(dataDir, "audit.jsonl"))
	if err != nil {
		return 0
	}
	return bytes.Count(bytes.TrimSpace(data), []byte("\n")) + boolInt(len(bytes.TrimSpace(data)) > 0)
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// ---- plumbing -------------------------------------------------------------------------------------

func (v *verifier) add(id string, level VerifyLevel, what, detail, fix string) {
	if level == VerifyPass || level == VerifySkip {
		fix = ""
	}
	v.report.Checks = append(v.report.Checks, VerifyCheck{ID: id, Level: level, What: what, Detail: detail, Fix: fix})
}

func (v *verifier) finish() VerifyReport {
	r := v.report
	for _, c := range r.Checks {
		switch c.Level {
		case VerifyPass:
			r.Passed++
		case VerifyFail:
			r.Failed++
		case VerifyWarn:
			r.Warned++
		case VerifySkip:
			r.Skipped++
		}
	}
	r.OK = r.Failed == 0
	switch {
	case r.Failed > 0:
		var first []string
		for _, c := range r.Checks {
			if c.Level == VerifyFail {
				first = append(first, c.ID)
			}
		}
		r.Summary = fmt.Sprintf("%d failed (%s), %d passed, %d warnings. Fix the failures first, restart with start_process_app and verify again.", r.Failed, strings.Join(first, ", "), r.Passed, r.Warned)
	case r.Warned > 0:
		r.Summary = fmt.Sprintf("usable: %d passed, %d warnings worth fixing.", r.Passed, r.Warned)
	default:
		r.Summary = fmt.Sprintf("all %d checks passed.", r.Passed)
	}
	return r
}

func (v *verifier) get(ctx context.Context, path string) reply {
	return v.do(ctx, http.MethodGet, path, nil)
}

func (v *verifier) post(ctx context.Context, path string, body any) reply {
	v.posts++
	return v.do(ctx, http.MethodPost, path, body)
}

func (v *verifier) do(ctx context.Context, method, path string, body any) reply {
	var rd io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, v.base+path, rd)
	if err != nil {
		return reply{err: err}
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := v.client.Do(req)
	if err != nil {
		return reply{err: err}
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
	r := reply{status: resp.StatusCode, body: raw}
	var obj map[string]any
	if json.Unmarshal(raw, &obj) == nil {
		r.obj = obj
	}
	return r
}

func describeReply(r reply) string {
	if r.err != nil {
		return r.err.Error()
	}
	text := strings.TrimSpace(string(r.body))
	if len(text) > 240 {
		text = text[:240] + "…"
	}
	return fmt.Sprintf("HTTP %d %s", r.status, text)
}

// errorCodes indexes an aap/1 refusal as path -> code -> true.
func errorCodes(obj map[string]any) map[string]map[string]bool {
	out := map[string]map[string]bool{}
	list, _ := obj["errors"].([]any)
	for _, item := range list {
		m, _ := item.(map[string]any)
		path, _ := m["path"].(string)
		code, _ := m["code"].(string)
		if out[path] == nil {
			out[path] = map[string]bool{}
		}
		out[path][code] = true
	}
	return out
}
