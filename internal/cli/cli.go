package cli

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"sort"
	"strings"
	"time"
)

// Exit codes.
const (
	ExitOK          = 0
	ExitError       = 1
	ExitUsage       = 2
	ExitNeedsAnswer = 3   // a tool needed approval (or a question an answer) and nobody could give it
	ExitInterrupted = 130 // Ctrl+C
)

// Version is stamped by the build.
var Version = "dev"

// IO is the process environment, injectable for tests.
type IO struct {
	In         io.Reader
	Out, Err   io.Writer
	InTTY      bool // stdin is an interactive terminal
	Color      bool
	Interrupts <-chan os.Signal // nil = none
	// TUI runs the full-screen client and returns its exit code. When set, an
	// interactive chat on a terminal uses it instead of the line REPL (unless
	// -plain). It is a hook so that this package need not import the TUI.
	TUI func(be Backend, o TUIOptions) int
}

// TUIOptions is what the full-screen client needs from the command line.
type TUIOptions struct {
	Workspace string
	Session   string
	Yolo      bool
	Thinking  bool
}

// StdIO is the real process environment, with Ctrl+C wired up.
func StdIO() IO {
	ch := make(chan os.Signal, 2)
	signal.Notify(ch, os.Interrupt)
	return IO{
		In: os.Stdin, Out: os.Stdout, Err: os.Stderr,
		InTTY: isTerminal(os.Stdin), Color: supportsColor(os.Stderr),
		Interrupts: ch,
	}
}

const usage = `agentgo-cli - AgentGo in the terminal

Usage:
  agentgo-cli [flags]                    interactive chat (full-screen on a terminal)
  agentgo-cli tui [flags]                the full-screen chat explicitly
  agentgo-cli run [flags] "task"         run one task and exit (also: pipe the task on stdin)
  agentgo-cli sessions                   list saved conversations
  agentgo-cli plugins [--dump] [--init]
                                       list plugins and their state; --dump adds needs, the
                                       manifest in effect, and manifest entries this build lacks;
                                       --init writes a manifest of this build's plugins to edit
  agentgo-cli tools [--dump] [--init]
                                       list registered tools; --dump adds the declarations from
                                       tools.json and why any of them could not load;
                                       --init writes an example tools.json to edit
  agentgo-cli capabilities [--json] [--schemas]
                                         everything the runtime can do, as a machine-readable document;
                                         --schemas adds each tool's parameter JSON Schema
  agentgo-cli friction [--days N]        how often it asked for approval and how long it waited
                                         (N=0 means all of it)
  agentgo-cli matrix [--limit N] [--json]
                                       what the App Matrix kernel admitted, refused and recorded;
                                       refusals carry the rule that fired
  agentgo-cli proactive [--days N] [--json] [--scan]
                                       proactive shadow report: correction rate, repeated corrections,
                                       candidate ledger, replay match rate and calibration;
                                       --scan first runs one scan now (idempotent; the model pass
                                       obeys its own hourly budget)
  agentgo-cli apps [--scan] [--json]
                                       inner apps (AAP) this runtime knows; --scan shows what the
                                       configured directories contain via agentgo-app.json
  agentgo-cli approvals                  list tool calls waiting for a decision
  agentgo-cli approve|deny ID...|all     decide them (an approved run continues)
  agentgo-cli version

Flags (before the task):
  -w, -workspace DIR   directory the agent works in (default: current directory)
  -session ID          continue a saved conversation
  -continue            continue the most recent conversation
  -yolo                approve every tool call without asking
  -json                machine-readable output: one JSON event per line on stdout
  -plain               line-mode chat instead of the full-screen one
  -thinking            show the model's reasoning
  -api responses       use the Responses API (streams reasoning summaries)
  -v                   show the runtime's log lines on stderr (always kept in agentgo.log)

Exit codes: 0 ok, 1 error, 2 usage, 3 approval/answer needed but nobody to ask
(re-run with -yolo or interactively), 130 interrupted.

Model settings come from AgentGo's saved configuration; AZURE_OPENAI_API_KEY and
AZURE_OPENAI_API_ENDPOINT override them for the process.
`

type options struct {
	cfg      Config
	session  string
	cont     bool
	yolo     bool
	json     bool
	schemas  bool
	days     int
	limit    int
	dump     bool
	initFile bool
	scan     bool
	thinking bool
	plain    bool
}

func parseFlags(name string, args []string, errW io.Writer) (options, []string, error) {
	var o options
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(errW)
	fs.StringVar(&o.cfg.Workspace, "workspace", "", "")
	fs.StringVar(&o.cfg.Workspace, "w", "", "")
	fs.StringVar(&o.session, "session", "", "")
	fs.BoolVar(&o.cont, "continue", false, "")
	fs.BoolVar(&o.yolo, "yolo", false, "")
	fs.BoolVar(&o.json, "json", false, "")
	fs.BoolVar(&o.schemas, "schemas", false, "")
	fs.IntVar(&o.days, "days", 0, "")
	fs.IntVar(&o.limit, "limit", 0, "")
	fs.BoolVar(&o.dump, "dump", false, "")
	fs.BoolVar(&o.initFile, "init", false, "")
	fs.BoolVar(&o.scan, "scan", false, "")
	fs.BoolVar(&o.thinking, "thinking", false, "")
	fs.BoolVar(&o.plain, "plain", false, "")
	fs.StringVar(&o.cfg.API, "api", "", "")
	fs.BoolVar(&o.cfg.Verbose, "v", false, "")
	if err := fs.Parse(args); err != nil {
		return o, nil, err
	}
	if o.session != "" && o.cont {
		return o, nil, fmt.Errorf("-session and -continue are mutually exclusive")
	}
	return o, fs.Args(), nil
}

// Main runs the CLI and returns the process exit code.
func Main(args []string, env IO, open OpenFunc) int {
	if len(args) > 0 {
		switch args[0] {
		case "help", "-h", "-help", "--help":
			fmt.Fprint(env.Out, usage)
			return ExitOK
		case "version", "-version", "--version":
			fmt.Fprintln(env.Out, "agentgo-cli", Version)
			return ExitOK
		}
	}
	cmd := "chat"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		switch args[0] {
		case "chat", "tui", "run", "sessions", "plugins", "tools", "capabilities", "friction", "matrix", "proactive", "apps", "approvals", "approve", "deny":
			cmd, args = args[0], args[1:]
		default:
			cmd = "run" // agentgo-cli "fix the bug"
		}
	}
	o, rest, err := parseFlags(cmd, args, env.Err)
	if err != nil {
		if err == flag.ErrHelp {
			fmt.Fprint(env.Out, usage)
			return ExitOK
		}
		return ExitUsage
	}

	var prompt string
	piped := false
	if cmd == "run" {
		prompt = strings.TrimSpace(strings.Join(rest, " "))
		if !env.InTTY {
			if b, _ := io.ReadAll(env.In); len(strings.TrimSpace(string(b))) > 0 {
				piped = true
				if prompt != "" {
					prompt += "\n\n"
				}
				prompt += strings.TrimSpace(string(b))
			}
		}
		if prompt == "" {
			fmt.Fprintln(env.Err, "run: no task given (pass it as an argument or on stdin)")
			return ExitUsage
		}
	} else if cmd == "approve" || cmd == "deny" {
		if len(rest) == 0 {
			fmt.Fprintf(env.Err, "usage: agentgo-cli %s ID... | all\n", cmd)
			return ExitUsage
		}
	} else if len(rest) > 0 {
		fmt.Fprintf(env.Err, "%s: unexpected argument %q\n", cmd, rest[0])
		return ExitUsage
	}

	// Only commands that work in a directory pin one; the others use whatever
	// workspace AgentGo last had.
	if (cmd == "run" || cmd == "chat" || cmd == "tui") && strings.TrimSpace(o.cfg.Workspace) == "" {
		o.cfg.Workspace, _ = os.Getwd()
	}

	// The full-screen client owns the terminal: log lines on stderr would tear
	// the screen, so they stay in agentgo.log even with -v.
	useTUI := (cmd == "chat" || cmd == "tui") && env.TUI != nil && env.InTTY && !o.plain && !o.json
	if useTUI {
		o.cfg.Verbose = false
	}

	be, err := open(o.cfg)
	if err != nil {
		fmt.Fprintln(env.Err, "agentgo-cli:", err)
		return ExitError
	}
	defer be.Close()

	switch cmd {
	case "sessions":
		return listSessions(be, env)
	case "plugins":
		return listPlugins(be, env, o.dump, o.initFile, o.json)
	case "tools":
		return listTools(be, env, o.initFile, o.dump)
	case "capabilities":
		return listCapabilities(be, env, o.json, o.schemas)
	case "friction":
		return listFriction(be, env, o.json, o.days)
	case "matrix":
		return listMatrix(be, env, o.json, o.limit)
	case "proactive":
		return listProactive(be, env, o.json, o.days, o.scan)
	case "apps":
		return listApps(be, env, o.scan, o.json)
	case "approvals":
		return listApprovals(be, env)
	}

	in := bufio.NewReader(env.In)
	chat := &Chat{
		B: be, In: in, Prompt: env.Err, Yolo: o.yolo,
		Ask: env.InTTY && !piped,
		R:   &Renderer{Out: env.Out, Err: env.Err, JSON: o.json, Thinking: o.thinking, Color: env.Color},
	}
	if cmd == "approve" || cmd == "deny" {
		return decide(chat, rest, cmd == "approve", env)
	}
	if err := pickSession(be, chat, o); err != nil {
		fmt.Fprintln(env.Err, "agentgo-cli:", err)
		return ExitError
	}
	if cmd == "run" {
		return runOnce(chat, prompt, env)
	}
	if useTUI {
		return env.TUI(be, TUIOptions{Workspace: o.cfg.Workspace, Session: chat.Session, Yolo: o.yolo, Thinking: o.thinking})
	}
	if cmd == "tui" {
		fmt.Fprintln(env.Err, "tui: needs an interactive terminal (use `agentgo-cli run` for scripts)")
		return ExitUsage
	}
	return repl(chat, in, env, o)
}

// pickSession applies -session / -continue.
func pickSession(be Backend, c *Chat, o options) error {
	switch {
	case o.session != "":
		c.Session = o.session
	case o.cont:
		list, err := be.Sessions()
		if err != nil {
			return err
		}
		if len(list) == 0 {
			return fmt.Errorf("-continue: no saved conversation")
		}
		c.Session = list[0].ID
	}
	return nil
}

// watchInterrupts cancels the current run on Ctrl+C. A second Ctrl+C while the
// run is still winding down (or none was running) ends the process via onExit.
func watchInterrupts(c *Chat, ch <-chan os.Signal, onIdle func()) (stop func()) {
	if ch == nil {
		return func() {}
	}
	done := make(chan struct{})
	go func() {
		for {
			select {
			case <-ch:
				if c.Cancel() {
					c.R.Notice("cancelling…")
					continue
				}
				onIdle()
			case <-done:
				return
			}
		}
	}()
	return func() { close(done) }
}

func runOnce(c *Chat, prompt string, env IO) int {
	exit := make(chan struct{}, 1)
	stop := watchInterrupts(c, env.Interrupts, func() { exit <- struct{}{} })
	defer stop()

	res := make(chan Outcome, 1)
	go func() { res <- c.Turn(prompt) }()

	var out Outcome
	select {
	case out = <-res:
	case <-exit:
		return ExitInterrupted
	}
	if c.Session != "" && !c.R.JSON {
		fmt.Fprintf(env.Err, "session %s\n", c.Session)
	}
	return exitFor(out, c, env)
}

func exitFor(out Outcome, c *Chat, env IO) int {
	switch {
	case out.Interrupted:
		return ExitInterrupted
	case out.Error != "":
		fmt.Fprintln(env.Err, "error:", out.Error)
		return ExitError
	case len(out.Unresolved) > 0:
		for _, p := range out.Unresolved {
			if p.Type == "question" {
				fmt.Fprintf(env.Err, "the agent asked: %s\n", strings.TrimSpace(p.Content))
				continue
			}
			fmt.Fprintf(env.Err, "approval needed: %s %s\n", p.ToolName, oneLine(p.Arguments, 200))
		}
		fmt.Fprintln(env.Err, "nobody to ask: re-run with -yolo, use the interactive chat, or decide later with `agentgo-cli approve|deny ID` (see `agentgo-cli approvals`)")
		return ExitNeedsAnswer
	}
	return ExitOK
}

func listSessions(be Backend, env IO) int {
	list, err := be.Sessions()
	if err != nil {
		fmt.Fprintln(env.Err, "agentgo-cli:", err)
		return ExitError
	}
	for _, s := range list {
		when := ""
		if s.UpdatedAt > 0 {
			when = time.Unix(s.UpdatedAt, 0).Format("2006-01-02 15:04")
		}
		fmt.Fprintf(env.Out, "%s\t%s\t%d msgs\t%s\n", s.ID, when, s.Messages, s.Title)
	}
	return ExitOK
}

func listApprovals(be Backend, env IO) int {
	pending := be.Pending()
	for _, p := range pending {
		if p.Type == "question" {
			fmt.Fprintf(env.Out, "%s\tquestion\t%s\t(%s; answer it in the chat, or drop it with `deny`)\n",
				p.ApprovalID, oneLine(p.Content, 100), p.Arguments)
			continue
		}
		fmt.Fprintf(env.Out, "%s\t%s\t%s\n", p.ApprovalID, p.ToolName, oneLine(p.Arguments, 120))
	}
	if len(pending) == 0 {
		fmt.Fprintln(env.Err, "nothing is waiting for approval")
	}
	return ExitOK
}

// decide settles pauses left behind by earlier runs ("all" = every one).
func decide(c *Chat, ids []string, approved bool, env IO) int {
	byID := map[string]Message{}
	var all []Message
	for _, p := range c.B.Pending() {
		byID[p.ApprovalID] = p
		if approved && p.Type == "question" {
			// "approve all" cannot answer a question; leave it for the chat.
			fmt.Fprintf(env.Err, "skipping question %s: it needs an answer, not an approval\n", p.ApprovalID)
			continue
		}
		all = append(all, p)
	}
	targets := all
	if len(ids) != 1 || ids[0] != "all" {
		targets = nil
		for _, id := range ids {
			p, ok := byID[id]
			if !ok {
				fmt.Fprintf(env.Err, "no pending approval %q (see: agentgo-cli approvals)\n", id)
				return ExitError
			}
			targets = append(targets, p)
		}
	}
	code := ExitOK
	for _, p := range targets {
		out := c.Resolve(p, approved)
		c.R.EndTurn()
		if rc := exitFor(out, c, env); rc != ExitOK {
			code = rc
		}
	}
	return code
}

// listPlugins prints the plugin list, or with dump the whole tree: what each plugin needs, whether its
// needs are met now, and which manifest is in effect. The short form is what a person runs to see
// "is it on"; the dump is what they run when the answer surprises them.
//
// init writes a manifest for the plugins this build has, which is how a person gets a file to edit:
// hand-writing one requires knowing every plugin name, which is the list they are trying to see.
// listTools prints the registered tools. With init it writes an example tools.json instead, because
// hand-writing the declaration format requires knowing it and an example that runs is the shortest
// explanation. With dump it adds the declarations that failed to load, which is what someone runs when
// their tool is missing.
func listTools(be Backend, env IO, initFile, dump bool) int {
	if initFile {
		writer, ok := be.(DeclaredToolsWriter)
		if !ok {
			fmt.Fprintln(env.Err, "this backend cannot write a tools.json template")
			return ExitError
		}
		path, err := writer.WriteDeclaredToolsTemplate()
		if err != nil {
			fmt.Fprintln(env.Err, "tools --init: "+err.Error())
			return ExitError
		}
		fmt.Fprintln(env.Out, path)
		return ExitOK
	}
	for _, t := range be.Tools() {
		fmt.Fprintln(env.Out, t)
	}
	if !dump {
		return ExitOK
	}
	dumper, ok := be.(DeclaredToolsReporter)
	if !ok {
		fmt.Fprintln(env.Err, "this backend cannot report declared tools")
		return ExitError
	}
	status := dumper.DeclaredToolsStatus()
	fmt.Fprintln(env.Out)
	path, _ := status["path"].(string)
	if path == "" {
		fmt.Fprintln(env.Out, "声明式工具: （没有数据目录）")
		return ExitOK
	}
	source, _ := status["source"].(string)
	if source == "" {
		fmt.Fprintf(env.Out, "声明式工具: %s（不存在；agentgo-cli tools --init 生成一份）\n", path)
		return ExitOK
	}
	fmt.Fprintf(env.Out, "声明式工具: %s\n", source)
	if names, ok := status["tools"].([]string); ok && len(names) > 0 {
		fmt.Fprintf(env.Out, "  已加载 %d 个: %s\n", len(names), strings.Join(names, ", "))
	}
	// Problems are the point of --dump: a declaration that failed is not in the tool list, and "it did
	// not appear" is not an explanation.
	if problems, ok := status["problems"].(map[string]string); ok && len(problems) > 0 {
		fmt.Fprintln(env.Out, "  未能加载:")
		names := make([]string, 0, len(problems))
		for name := range problems {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			fmt.Fprintf(env.Out, "    %-28s %s\n", name, problems[name])
		}
	}
	return ExitOK
}

// listApps prints the apps this runtime knows, or with scan what the configured directories contain.
//
// Scan is separate from list because the two failures look the same from outside: an app that is not
// listed may be in the wrong directory, misnamed, invalid, or a duplicate, and scanning names which one.
func listApps(be Backend, env IO, scan, asJSON bool) int {
	reporter, ok := be.(AppReporter)
	if !ok {
		fmt.Fprintln(env.Err, "this backend cannot report apps")
		return ExitError
	}
	if scan {
		// A scan reports what is on disk; it does not import. Importing happens when the runtime loads,
		// and a scan that also imported would make "check whether this will work" a side effect.
		doc := reporter.AppScan()
		if ok, _ := doc["success"].(bool); !ok {
			msg := textOf(doc, "error")
			if msg == "" {
				msg = "扫描失败"
			}
			fmt.Fprintln(env.Err, "apps --scan: "+msg)
			return ExitError
		}
		if asJSON {
			b, err := json.MarshalIndent(doc, "", "  ")
			if err != nil {
				fmt.Fprintln(env.Err, "apps --scan: "+err.Error())
				return ExitError
			}
			fmt.Fprintln(env.Out, string(b))
			return ExitOK
		}
		fmt.Fprint(env.Out, textOf(doc, "text"))
		return ExitOK
	}
	format := "text"
	if asJSON {
		format = "json"
	}
	doc, err := reporter.AppList(format)
	if err != nil {
		fmt.Fprintln(env.Err, "apps: "+err.Error())
		return ExitError
	}
	fmt.Fprint(env.Out, doc)
	if !strings.HasSuffix(doc, "\n") {
		fmt.Fprintln(env.Out)
	}
	return ExitOK
}

// textOf returns a string field from a report map, or "".
func textOf(m map[string]any, key string) string {
	if s, ok := m[key].(string); ok {
		return s
	}
	return ""
}

func listPlugins(be Backend, env IO, dump, initFile, asJSON bool) int {
	if initFile {
		writer, ok := be.(PluginManifestWriter)
		if !ok {
			fmt.Fprintln(env.Err, "this backend cannot write the plugin manifest")
			return ExitError
		}
		path, err := writer.WritePluginManifest()
		if err != nil {
			fmt.Fprintln(env.Err, "plugins --init: "+err.Error())
			return ExitError
		}
		fmt.Fprintln(env.Out, path)
		return ExitOK
	}
	if !dump {
		for _, p := range be.Plugins() {
			state := p.State
			// A plugin kept out by configuration has not started and is not pending: saying
			// "pending" for something that will never start sends a person looking for a bug.
			if p.Disabled && state != "running" {
				state = "disabled"
			}
			line := fmt.Sprintf("%-22s %s", p.Name, state)
			if p.Error != "" {
				line += "  " + oneLine(p.Error, 100)
			}
			fmt.Fprintln(env.Out, line)
		}
		return ExitOK
	}
	dumper, ok := be.(PluginDumper)
	if !ok {
		fmt.Fprintln(env.Err, "this backend cannot dump the plugin tree")
		return ExitError
	}
	format := "text"
	if asJSON {
		format = "json"
	}
	doc, err := dumper.PluginDump(format)
	if err != nil {
		fmt.Fprintln(env.Err, "plugins: "+err.Error())
		return ExitError
	}
	fmt.Fprint(env.Out, doc)
	if !strings.HasSuffix(doc, "\n") {
		fmt.Fprintln(env.Out)
	}
	return ExitOK
}

// listCapabilities prints the capability document. Without a backend that can
// describe itself (a test backend), it says so rather than printing an empty
// document that reads like "this runtime can do nothing".
func listCapabilities(be Backend, env IO, asJSON, withSchemas bool) int {
	describer, ok := be.(Inventoryer)
	if !ok {
		fmt.Fprintln(env.Err, "this backend cannot describe its capabilities")
		return ExitError
	}
	format := "text"
	if asJSON {
		format = "json"
	}
	doc, err := describer.Inventory(format, withSchemas)
	if err != nil {
		fmt.Fprintln(env.Err, "capabilities: "+err.Error())
		return ExitError
	}
	fmt.Fprint(env.Out, doc)
	if !strings.HasSuffix(doc, "\n") {
		fmt.Fprintln(env.Out)
	}
	return ExitOK
}

// listFriction prints how often the runtime interrupted a person, so a policy change
// can be judged by a number. Without a backend that can measure it, it says so rather
// than printing zeros that read like "nothing ever interrupts you".
func listFriction(be Backend, env IO, asJSON bool, days int) int {
	measurer, ok := be.(Frictioner)
	if !ok {
		fmt.Fprintln(env.Err, "this backend cannot measure approval friction")
		return ExitError
	}
	format := "text"
	if asJSON {
		format = "json"
	}
	doc, err := measurer.Friction(format, days)
	if err != nil {
		fmt.Fprintln(env.Err, "friction: "+err.Error())
		return ExitError
	}
	fmt.Fprint(env.Out, doc)
	if !strings.HasSuffix(doc, "\n") {
		fmt.Fprintln(env.Out)
	}
	return ExitOK
}

// MatrixReporter is implemented by backends that keep the App Matrix ledger.
// Separate from Backend so a test backend that only needs the chat loop does not
// have to answer it; `agentgo-cli matrix` says so when it is missing.
type MatrixReporter interface {
	// MatrixLedger renders what the kernel admitted, refused and recorded.
	// format is "json" or "text"; limit <= 0 shows everything kept.
	MatrixLedger(format string, limit int) (string, error)
}

func listMatrix(be Backend, env IO, asJSON bool, limit int) int {
	reporter, ok := be.(MatrixReporter)
	if !ok {
		fmt.Fprintln(env.Err, "this backend does not keep an App Matrix ledger")
		return ExitError
	}
	format := "text"
	if asJSON {
		format = "json"
	}
	doc, err := reporter.MatrixLedger(format, limit)
	if err != nil {
		fmt.Fprintln(env.Err, "matrix: "+err.Error())
		return ExitError
	}
	fmt.Fprint(env.Out, doc)
	if !strings.HasSuffix(doc, "\n") {
		fmt.Fprintln(env.Out)
	}
	return ExitOK
}

// ProactiveReporter is implemented by backends that collect proactive
// observations. Separate from Backend so a test backend need not answer it.
type ProactiveReporter interface {
	// ProactiveReport renders the shadow report. format is "json" or "text";
	// days <= 0 means a week.
	ProactiveReport(format string, days int) (string, error)
}

// ProactiveScanner is implemented by backends that can run one scan on demand.
// Separate from ProactiveReporter: reading a report must never be a reason for a
// model call, so the report command only scans when asked to.
type ProactiveScanner interface {
	// ProactiveScan runs the deterministic pass and, when the budget and the
	// switch allow, the model pass, and says what it did. It is idempotent.
	ProactiveScan() (string, error)
}

func listProactive(be Backend, env IO, asJSON bool, days int, scan bool) int {
	reporter, ok := be.(ProactiveReporter)
	if !ok {
		fmt.Fprintln(env.Err, "this backend does not collect proactive observations")
		return ExitError
	}
	if days <= 0 {
		days = 7
	}
	format := "text"
	if asJSON {
		format = "json"
	}
	if scan {
		scanner, ok := be.(ProactiveScanner)
		if !ok {
			fmt.Fprintln(env.Err, "this backend cannot run a proactive scan")
			return ExitError
		}
		// The scan's own account goes to stderr so `--json` output stays one
		// parseable document on stdout.
		msg, err := scanner.ProactiveScan()
		if err != nil {
			fmt.Fprintln(env.Err, "proactive --scan: "+err.Error())
			return ExitError
		}
		fmt.Fprintln(env.Err, strings.TrimRight(msg, "\n"))
	}
	doc, err := reporter.ProactiveReport(format, days)
	if err != nil {
		fmt.Fprintln(env.Err, "proactive: "+err.Error())
		return ExitError
	}
	fmt.Fprint(env.Out, doc)
	if !strings.HasSuffix(doc, "\n") {
		fmt.Fprintln(env.Out)
	}
	return ExitOK
}
