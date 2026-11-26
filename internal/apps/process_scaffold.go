package apps

import (
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"text/template"
)

// ScaffoldProcessApp writes the skeleton of a process app: the protocol kit, a server with one stub handler
// per action, a declaration, and a README.
//
// The point of generating this rather than letting the agent write it freehand is what stays the same
// from one app to the next. Discovery, previews, idempotency, aggregated validation errors and the audit
// log are not the interesting part of any app, and an agent that writes them from memory gets some of
// them subtly wrong (a retry that sends twice, an error list that stops at the first mistake). The kit has
// them once, tested; the agent writes only the handlers, which are the part that is actually new.
//
// The declaration is validated before it is written, so a scaffold cannot produce an app this runtime
// would then refuse to load.

//go:embed templates/aap_kit.py templates/server.py.tmpl templates/README.md.tmpl
var processTemplates embed.FS

// ScaffoldField is one field a request to an action may carry.
type ScaffoldField struct {
	Name        string
	Type        string // string, integer, number, boolean, array or object
	Required    bool
	Description string
}

// ScaffoldAction is one thing the app can do.
type ScaffoldAction struct {
	Name        string
	Description string
	// Mutating says the action changes something outside the app. It then needs an idempotency id and
	// supports previews.
	Mutating bool
	// Risk is low, medium, high or critical. A mutating action defaults to medium; one that cannot be
	// taken back (a message sent, a record deleted) should say high.
	Risk   string
	Fields []ScaffoldField
}

// ProcessScaffoldRequest describes the app to create.
type ProcessScaffoldRequest struct {
	Name        string
	Description string
	// Dir is the folder to create; it is where the program will live.
	Dir string
	// Port is the port the app listens on; 0 picks a free one from 17900-17999.
	Port int
	// UsedPorts are ports other apps already declare, which a picked port avoids.
	UsedPorts map[int]bool
	Actions   []ScaffoldAction
	// Overwrite replaces files of an existing app. Without it a folder that already holds one is left
	// alone, so scaffolding twice cannot erase the handlers someone has since written.
	Overwrite bool
}

// ProcessScaffoldResult says what was created.
type ProcessScaffoldResult struct {
	Dir         string
	Files       []string
	Port        int
	BaseURL     string
	Command     []string
	Declaration string
}

var (
	scaffoldNamePattern   = regexp.MustCompile(`^[a-z][a-z0-9-]{1,38}[a-z0-9]$`)
	scaffoldActionPattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,38}$`)
	scaffoldTypes         = map[string]bool{"string": true, "integer": true, "number": true, "boolean": true, "array": true, "object": true}
	// Names the protocol or the invoker already uses; an action of the same name would shadow them.
	scaffoldReserved = map[string]bool{"ping": true, "discover": true, "info": true}
)

const (
	scaffoldPortLow  = 17900
	scaffoldPortHigh = 17999
)

// ScaffoldProcessApp creates the files. Every problem with the request is reported together.
func ScaffoldProcessApp(req ProcessScaffoldRequest) (ProcessScaffoldResult, error) {
	req.Name = strings.TrimSpace(req.Name)
	req.Description = strings.TrimSpace(req.Description)
	req = withFieldDefaults(req)
	if problems := validateScaffold(req); len(problems) > 0 {
		return ProcessScaffoldResult{}, fmt.Errorf("the request has %d problem(s): %s", len(problems), strings.Join(problems, "; "))
	}
	dir, err := filepath.Abs(req.Dir)
	if err != nil {
		return ProcessScaffoldResult{}, err
	}
	if !req.Overwrite {
		for _, name := range []string{AppManifestFileName, "server.py"} {
			if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
				return ProcessScaffoldResult{}, fmt.Errorf("%s already holds an app (%s exists); to start over set overwrite, which replaces server.py and the declaration - to add an action instead, edit server.py and run `python server.py --sync-declaration`", dir, name)
			}
		}
	}
	port, err := choosePort(req.Port, req.UsedPorts)
	if err != nil {
		return ProcessScaffoldResult{}, err
	}

	python := "python3"
	if runtime.GOOS == "windows" {
		python = "python"
	}
	decl := scaffoldDeclaration(req, port, python)
	decl.Source = filepath.Join(dir, AppManifestFileName)
	if err := decl.Validate(); err != nil {
		return ProcessScaffoldResult{}, fmt.Errorf("the generated declaration is not valid: %w", err)
	}

	view := newScaffoldView(req, port)
	files := map[string][]byte{}
	kit, err := processTemplates.ReadFile("templates/aap_kit.py")
	if err != nil {
		return ProcessScaffoldResult{}, err
	}
	files["aap_kit.py"] = kit
	for file, tmpl := range map[string]string{"server.py": "templates/server.py.tmpl", "README.md": "templates/README.md.tmpl"} {
		out, err := renderTemplate(tmpl, view)
		if err != nil {
			return ProcessScaffoldResult{}, fmt.Errorf("render %s: %w", file, err)
		}
		files[file] = out
	}
	manifest, err := json.MarshalIndent(decl, "", "  ")
	if err != nil {
		return ProcessScaffoldResult{}, err
	}
	files[AppManifestFileName] = append(manifest, '\n')
	files[".gitignore"] = []byte("data/\nlogs/\n__pycache__/\n")

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return ProcessScaffoldResult{}, err
	}
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(dir, name), files[name], 0o644); err != nil {
			return ProcessScaffoldResult{}, fmt.Errorf("write %s: %w", name, err)
		}
	}
	return ProcessScaffoldResult{
		Dir: dir, Files: names, Port: port, BaseURL: decl.BaseURL,
		Command: decl.Start.Command, Declaration: decl.Source,
	}, nil
}

// withFieldDefaults fills in what the tool's description promises: a field that names no type is a string. A
// model that leaves the type out is doing what the schema invites, and refusing it costs a round trip (and an
// approval) for nothing. The caller's request is not changed: the slices are copied.
func withFieldDefaults(req ProcessScaffoldRequest) ProcessScaffoldRequest {
	actions := make([]ScaffoldAction, len(req.Actions))
	for i, a := range req.Actions {
		fields := make([]ScaffoldField, len(a.Fields))
		for j, f := range a.Fields {
			f.Type = strings.ToLower(strings.TrimSpace(f.Type))
			if f.Type == "" {
				f.Type = "string"
			}
			fields[j] = f
		}
		a.Fields = fields
		actions[i] = a
	}
	req.Actions = actions
	return req
}

func validateScaffold(req ProcessScaffoldRequest) []string {
	var problems []string
	if !scaffoldNamePattern.MatchString(req.Name) {
		problems = append(problems, fmt.Sprintf("name %q must be 3-40 characters of lower-case letters, digits and hyphens, starting with a letter (e.g. \"report-sender\")", req.Name))
	}
	if req.Description == "" {
		problems = append(problems, "description is empty; it is what a model reads to decide whether this app can help")
	}
	if strings.TrimSpace(req.Dir) == "" {
		problems = append(problems, "no folder to create the app in")
	}
	if len(req.Actions) == 0 {
		problems = append(problems, "no actions; an app that can do nothing is not worth starting")
	}
	if len(req.Actions) > 12 {
		problems = append(problems, "more than 12 actions; split the app")
	}
	seen := map[string]bool{}
	for i, a := range req.Actions {
		label := fmt.Sprintf("action %d (%q)", i+1, a.Name)
		switch {
		case !scaffoldActionPattern.MatchString(a.Name):
			problems = append(problems, label+" must be lower_snake_case")
		case scaffoldReserved[a.Name]:
			problems = append(problems, label+" uses a name the protocol reserves (ping, discover, info)")
		case seen[a.Name]:
			problems = append(problems, label+" is declared twice")
		}
		seen[a.Name] = true
		if strings.TrimSpace(a.Description) == "" {
			problems = append(problems, label+" has no description; a model chooses between actions by it")
		}
		switch strings.ToLower(strings.TrimSpace(a.Risk)) {
		case "", "low", "medium", "high", "critical":
		default:
			problems = append(problems, label+fmt.Sprintf(" has risk %q; use low, medium, high or critical", a.Risk))
		}
		if !a.Mutating && (strings.EqualFold(a.Risk, "high") || strings.EqualFold(a.Risk, "critical")) {
			problems = append(problems, label+" is read-only but has a high risk; if it changes something, mark it mutating")
		}
		fields := map[string]bool{}
		for _, f := range a.Fields {
			switch {
			case !scaffoldActionPattern.MatchString(f.Name):
				problems = append(problems, label+fmt.Sprintf(" field %q must be lower_snake_case", f.Name))
			case f.Name == "id" || f.Name == "dry_run":
				problems = append(problems, label+fmt.Sprintf(" field %q is reserved by the protocol: id is the idempotency id and dry_run the preview switch, and every changing action gets both automatically, so do not declare them; to name a record use another name such as task_id", f.Name))
			case fields[f.Name]:
				problems = append(problems, label+fmt.Sprintf(" field %q is declared twice", f.Name))
			case !scaffoldTypes[f.Type]:
				problems = append(problems, label+fmt.Sprintf(" field %q has type %q; use string, integer, number, boolean, array or object", f.Name, f.Type))
			}
			fields[f.Name] = true
		}
		if len(a.Fields) > 12 {
			problems = append(problems, label+" has more than 12 fields")
		}
	}
	if req.Port != 0 && (req.Port < 1024 || req.Port > 65535) {
		problems = append(problems, fmt.Sprintf("port %d is outside 1024-65535", req.Port))
	}
	return problems
}

func scaffoldDeclaration(req ProcessScaffoldRequest, port int, python string) AppDeclaration {
	decl := AppDeclaration{
		SchemaVersion: 1, Name: req.Name, Description: req.Description, Kind: "process",
		BaseURL:  "http://127.0.0.1:" + strconv.Itoa(port),
		Discover: "/api/discover", Health: "/api/ping",
		Start: &AppStart{Command: []string{python, "server.py"}, ReadySeconds: 20},
	}
	for _, a := range req.Actions {
		item := AppActionDeclaration{
			Name: a.Name, Method: "POST", Path: "/api/" + a.Name, Description: strings.TrimSpace(a.Description),
			Risk: effectiveScaffoldRisk(a),
		}
		if a.Mutating {
			item.Mutating, item.DryRunParam = true, "dry_run"
		} else {
			item.ReadOnly = true
		}
		decl.Actions = append(decl.Actions, item)
	}
	return decl
}

func effectiveScaffoldRisk(a ScaffoldAction) string {
	risk := strings.ToLower(strings.TrimSpace(a.Risk))
	if a.Mutating && (risk == "" || risk == "low") {
		return "medium"
	}
	if risk == "" {
		return "low"
	}
	return risk
}

// choosePort returns the requested port, or the first free one in the range that no other app uses.
func choosePort(want int, used map[int]bool) (int, error) {
	if want != 0 {
		if used[want] {
			return 0, fmt.Errorf("port %d is already declared by another app", want)
		}
		return want, nil
	}
	for p := scaffoldPortLow; p <= scaffoldPortHigh; p++ {
		if used[p] {
			continue
		}
		l, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(p))
		if err != nil {
			continue
		}
		l.Close()
		return p, nil
	}
	return 0, fmt.Errorf("no free port in %d-%d", scaffoldPortLow, scaffoldPortHigh)
}

// ---- rendering ----------------------------------------------------------------------------------

type scaffoldView struct {
	Name, Description, DocLine string
	Port                       int
	Actions                    []scaffoldViewAction
}

type scaffoldViewAction struct {
	Name, Description, Risk, Example, NotImplemented string
	Mutating                                         bool
	Fields                                           []ScaffoldField
}

func newScaffoldView(req ProcessScaffoldRequest, port int) scaffoldView {
	view := scaffoldView{Name: req.Name, Description: req.Description, Port: port}
	// The module docstring must stay on one line, cannot contain a quote that closes it, and a backslash
	// in it would be read as an escape.
	view.DocLine = strings.NewReplacer("\"", "'", "\\", "/", "\r", " ", "\n", " ").Replace(req.Description)
	for _, a := range req.Actions {
		example := map[string]any{}
		for _, f := range a.Fields {
			example[f.Name] = sampleValue(f.Type)
		}
		if a.Mutating {
			example["id"] = "unique-id-per-request"
		}
		view.Actions = append(view.Actions, scaffoldViewAction{
			Name: a.Name, Description: strings.TrimSpace(a.Description), Risk: effectiveScaffoldRisk(a),
			Mutating: a.Mutating, Fields: a.Fields, Example: pyLiteral(example),
			NotImplemented: a.Name + " is not implemented yet",
		})
	}
	return view
}

func sampleValue(typ string) any {
	switch typ {
	case "integer":
		return 1
	case "number":
		return 1.5
	case "boolean":
		return true
	case "array":
		return []any{}
	case "object":
		return map[string]any{}
	}
	return "example"
}

// pyLiteral renders a value as Python source. JSON is almost Python, but true, false and null are not,
// and a string that happens to contain "true" must survive; so the few shapes used here are written
// out rather than patched.
func pyLiteral(v any) string {
	switch x := v.(type) {
	case nil:
		return "None"
	case bool:
		if x {
			return "True"
		}
		return "False"
	case int:
		return strconv.Itoa(x)
	case float64:
		return strconv.FormatFloat(x, 'g', -1, 64)
	case string:
		return pyString(x)
	case []any:
		parts := make([]string, len(x))
		for i, item := range x {
			parts[i] = pyLiteral(item)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		parts := make([]string, len(keys))
		for i, k := range keys {
			parts[i] = pyString(k) + ": " + pyLiteral(x[k])
		}
		return "{" + strings.Join(parts, ", ") + "}"
	}
	return "None"
}

// pyString is a Python string literal. A JSON string is one, as long as it is not HTML-escaped.
func pyString(s string) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	return strings.TrimRight(b.String(), "\n")
}

func renderTemplate(path string, data any) ([]byte, error) {
	raw, err := processTemplates.ReadFile(path)
	if err != nil {
		return nil, err
	}
	t, err := template.New(filepath.Base(path)).Funcs(template.FuncMap{"py": pyString}).Parse(string(raw))
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	if err := t.Execute(&out, data); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
