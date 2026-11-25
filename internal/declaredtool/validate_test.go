package declaredtool

import (
	"runtime"
	"strings"
	"testing"
)

// baseHTTP is a valid declaration to modify, so each test changes one thing.
func baseHTTP() DeclaredTool {
	return DeclaredTool{
		Name:        "check_status",
		Description: "Check the status of a service.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"service": map[string]any{"type": "string"},
			},
			"required": []any{"service"},
		},
		Backend: BackendHTTP,
		HTTP:    &HTTPBackend{URL: "https://example.com/status"},
	}
}

func TestAValidDeclarationPasses(t *testing.T) {
	if err := baseHTTP().Validate(); err != nil {
		t.Fatalf("a well-formed declaration was rejected: %v", err)
	}
	// A real executable, not a shell builtin: on Windows "echo" is not a file, so a declaration naming it
	// could never run. That is exactly what validateCommand catches.
	cmd := DeclaredTool{
		Name: "list_things", Description: "List things.", Backend: BackendCommand,
		Command: &CommandBackend{Program: testProgram()},
	}
	if err := cmd.Validate(); err != nil {
		t.Fatalf("a valid command declaration was rejected: %v", err)
	}
}

// testProgram is an executable guaranteed to exist on the machine running the tests.
func testProgram() string {
	if runtime.GOOS == "windows" {
		return "cmd.exe"
	}
	return "sh"
}

// The rule that matters most: a tool that changes something may not claim to be harmless. A mutating
// tool that said LOW would be approved by a policy that trusts the declaration, which is the one thing
// the declaration must never be allowed to do.
func TestAMutatingToolCannotClaimToBeLowRisk(t *testing.T) {
	d := baseHTTP()
	d.Mutating = true
	if err := d.Validate(); err == nil {
		t.Fatal("a mutating tool with no risk was accepted")
	} else if !strings.Contains(err.Error(), "approved without asking") {
		t.Errorf("the error should say why: %v", err)
	}

	// Explicit LOW is the same case.
	d.Risk = "low"
	if err := d.Validate(); err == nil {
		t.Fatal("a mutating tool declaring LOW was accepted")
	}
	// MEDIUM and above are fine.
	for _, risk := range []string{"medium", "HIGH", "Critical"} {
		d.Risk = risk
		if err := d.Validate(); err != nil {
			t.Errorf("mutating with risk %s was rejected: %v", risk, err)
		}
	}
}

// A tool whose description is empty works and is never called: the model chooses by description, so an
// empty one is the worst failure because nothing reports it.
func TestAnEmptyDescriptionIsRejected(t *testing.T) {
	d := baseHTTP()
	d.Description = "   "
	if err := d.Validate(); err == nil {
		t.Fatal("an empty description was accepted")
	} else if !strings.Contains(err.Error(), "unusable") {
		t.Errorf("the error should say why: %v", err)
	}
}

// A declared tool must not look built-in: anything that classifies by name would treat it as one.
func TestAReservedPrefixIsRejected(t *testing.T) {
	for _, name := range []string{"browser_open", "code_edit", "shell_start", "mcp:thing", "re_triage"} {
		d := baseHTTP()
		d.Name = name
		if err := d.Validate(); err == nil {
			t.Errorf("%q was accepted despite the reserved prefix", name)
		}
	}
}

// Only http(s): a file:// URL would make "this backend cannot touch the filesystem" false, and that
// claim is why it is the safer of the two backends.
func TestOnlyHTTPSURLsAreAccepted(t *testing.T) {
	for _, url := range []string{"file:///etc/passwd", "javascript:alert(1)", "ftp://x/y", "/relative"} {
		d := baseHTTP()
		d.HTTP.URL = url
		if err := d.Validate(); err == nil {
			t.Errorf("url %q was accepted", url)
		}
	}
}

// A GET that mutates is contradictory, and the verb is what the receiving service reads.
func TestAMutatingGETIsRejected(t *testing.T) {
	d := baseHTTP()
	d.Mutating = true
	d.Risk = "medium"
	d.HTTP.Method = "get"
	if err := d.Validate(); err == nil {
		t.Fatal("a mutating GET was accepted")
	}
}

// A command that cannot be found would be offered to the model, tried, and fail. The failure belongs at
// load, reported once.
func TestAMissingProgramIsRejected(t *testing.T) {
	d := DeclaredTool{
		Name: "run_thing", Description: "Run a thing.", Backend: BackendCommand,
		Command: &CommandBackend{Program: "definitely-not-a-real-program-xyz"},
	}
	if err := d.Validate(); err == nil {
		t.Fatal("a missing program was accepted")
	} else if !strings.Contains(err.Error(), "cannot be found") {
		t.Errorf("the error should say what is wrong: %v", err)
	}
}

// A declaration naming one backend and filling in the other is a copy-paste error worth catching.
func TestMixingBackendsIsRejected(t *testing.T) {
	d := baseHTTP()
	d.Command = &CommandBackend{Program: testProgram()}
	if err := d.Validate(); err == nil {
		t.Fatal("a declaration with both backends was accepted")
	}

	d = DeclaredTool{
		Name: "x", Description: "d", Backend: BackendCommand,
		Command: &CommandBackend{Program: testProgram()}, HTTP: &HTTPBackend{URL: "https://x"},
	}
	if err := d.Validate(); err == nil {
		t.Fatal("a command declaration with an http block was accepted")
	}
}

func TestABadRiskLabelIsRejected(t *testing.T) {
	d := baseHTTP()
	d.Risk = "very bad"
	if err := d.Validate(); err == nil {
		t.Fatal("an unknown risk label was accepted")
	}
}

// Parameters must be an object schema when present; anything else is not something a model can fill.
func TestParametersMustBeAnObjectSchema(t *testing.T) {
	d := baseHTTP()
	d.Parameters = map[string]any{"type": "array"}
	if err := d.Validate(); err == nil {
		t.Fatal("a non-object parameter schema was accepted")
	}
	// No parameters at all is fine: a tool that takes nothing.
	d = baseHTTP()
	d.Parameters = nil
	if err := d.Validate(); err != nil {
		t.Errorf("a tool with no parameters was rejected: %v", err)
	}
}

// A disabled declaration is not offered, so a stale body must not break the app. It is skipped rather
// than validated.
func TestADisabledDeclarationIsNotValidated(t *testing.T) {
	d := baseHTTP()
	d.Disabled = true
	d.Description = ""
	d.HTTP.URL = "not a url"
	problems, dups := ValidateManifest([]DeclaredTool{d})
	if len(problems) != 0 || len(dups) != 0 {
		t.Fatalf("a disabled declaration produced problems: %v %v", problems, dups)
	}
}

// Validation reports every problem rather than stopping at the first: a person fixing a file wants the
// whole list.
func TestValidateManifestReportsEveryProblem(t *testing.T) {
	good := baseHTTP()
	good.Name = "good_one"
	bad1 := baseHTTP()
	bad1.Name = "bad_one"
	bad1.Description = ""
	bad2 := baseHTTP()
	bad2.Name = "bad_two"
	bad2.Backend = "carrier-pigeon"

	problems, _ := ValidateManifest([]DeclaredTool{good, bad1, bad2})
	if len(problems) != 2 {
		t.Fatalf("problems = %v, want both", problems)
	}
	if _, ok := problems["good_one"]; ok {
		t.Error("the valid declaration was reported as a problem")
	}
}

// Two entries with one name would make one of them silently never register.
func TestDuplicateNamesAreReported(t *testing.T) {
	a := baseHTTP()
	b := baseHTTP()
	_, dups := ValidateManifest([]DeclaredTool{a, b})
	if len(dups) != 1 || dups[0] != a.Name {
		t.Fatalf("dups = %v", dups)
	}
}
