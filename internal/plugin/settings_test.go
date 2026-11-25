package plugin

import (
	"encoding/json"
	"strings"
	"testing"
)

// Absent keys take their default. A plugin with no settings and a plugin whose settings all miss must
// behave the same: every read is the default.
func TestAbsentSettingsTakeDefaults(t *testing.T) {
	var s *Settings
	if s.Int("n", 7) != 7 || s.Bool("b", true) != true || s.String("x", "d") != "d" {
		t.Fatal("a nil Settings must answer with defaults")
	}
	empty := NewSettings(nil)
	if empty.Int("n", 7) != 7 || empty.Has("n") {
		t.Fatal("an empty map must answer with defaults")
	}
}

// JSON has one number type, so a plain 3 arrives as float64 and must read as 3. A fraction must be
// reported rather than truncated: "depth: 2.7" silently meaning 2 is the kind of thing that gets
// discovered months later.
func TestNumbersReadWholeValuesAndRejectFractions(t *testing.T) {
	var raw map[string]any
	if err := json.Unmarshal([]byte(`{"depth":3,"ratio":2.7,"quoted":"5"}`), &raw); err != nil {
		t.Fatal(err)
	}
	s := NewSettings(raw)
	if got := s.Int("depth", 0); got != 3 {
		t.Errorf("depth = %d, want 3", got)
	}
	if got := s.Int("quoted", 0); got != 5 {
		t.Errorf("a number written as text should read as 5, got %d", got)
	}
	if got := s.Int("ratio", 9); got != 9 {
		t.Errorf("a fraction should fall back to the default, got %d", got)
	}
	if p := s.Problems(); len(p) != 1 || !strings.Contains(p[0], "not a whole number") {
		t.Fatalf("problems = %v", p)
	}
}

// Booleans accept the spellings people actually type in a hand-edited file.
func TestBooleansAcceptHandWrittenSpellings(t *testing.T) {
	var raw map[string]any
	if err := json.Unmarshal([]byte(`{"a":true,"b":"false","c":"1","d":"off","e":0}`), &raw); err != nil {
		t.Fatal(err)
	}
	s := NewSettings(raw)
	cases := map[string]bool{"a": true, "b": false, "c": true, "d": false, "e": false}
	for key, want := range cases {
		if got := s.Bool(key, !want); got != want {
			t.Errorf("%s = %v, want %v", key, got, want)
		}
	}
}

// A list may be written as one string, because a setting that usually holds one value often is.
func TestStringsAcceptsOneValueOrAList(t *testing.T) {
	var raw map[string]any
	if err := json.Unmarshal([]byte(`{"one":"a.com","many":["x","y"],"csv":"a.com, b.com"}`), &raw); err != nil {
		t.Fatal(err)
	}
	s := NewSettings(raw)
	if got := s.Strings("one", nil); len(got) != 1 || got[0] != "a.com" {
		t.Errorf("one = %v", got)
	}
	if got := s.Strings("many", nil); len(got) != 2 || got[0] != "x" {
		t.Errorf("many = %v", got)
	}
	if got := s.Strings("csv", nil); len(got) != 2 || got[1] != "b.com" {
		t.Errorf("csv = %v", got)
	}
}

// The most common manifest mistake is a misspelled key: the file says depth, the plugin reads depht,
// and nothing happens. Unknown is what makes it visible.
func TestUnknownNamesTheKeysThePluginNeverRead(t *testing.T) {
	var raw map[string]any
	if err := json.Unmarshal([]byte(`{"depth":3,"depht":4}`), &raw); err != nil {
		t.Fatal(err)
	}
	s := NewSettings(raw)
	_ = s.Int("depth", 0)
	unknown := s.Unknown()
	if len(unknown) != 1 || unknown[0] != "depht" {
		t.Fatalf("unknown = %v, want the misspelling", unknown)
	}
	warn := s.Warn()
	if !strings.Contains(warn, "depht") {
		t.Errorf("warn should name the misspelling: %q", warn)
	}
}

// A value that was read but could not be used is a different complaint from an unknown key: the fix
// is to change the value, not to remove the key.
func TestWarnSeparatesUnknownKeysFromUnusableValues(t *testing.T) {
	var raw map[string]any
	if err := json.Unmarshal([]byte(`{"depth":2.5,"typo":1}`), &raw); err != nil {
		t.Fatal(err)
	}
	s := NewSettings(raw)
	_ = s.Int("depth", 0)
	warn := s.Warn()
	if !strings.Contains(warn, "ignored values") || !strings.Contains(warn, "depth") {
		t.Errorf("warn should report the unusable value: %q", warn)
	}
	if !strings.Contains(warn, "unknown keys") || !strings.Contains(warn, "typo") {
		t.Errorf("warn should report the unknown key: %q", warn)
	}
}

// Nothing to say means an empty string, so a caller can log unconditionally.
func TestWarnIsEmptyWhenEverythingWasUsed(t *testing.T) {
	var raw map[string]any
	if err := json.Unmarshal([]byte(`{"depth":3}`), &raw); err != nil {
		t.Fatal(err)
	}
	s := NewSettings(raw)
	_ = s.Int("depth", 0)
	if w := s.Warn(); w != "" {
		t.Fatalf("warn = %q, want empty", w)
	}
}

// A plugin that needs something this type does not cover reads Raw, which does not mark keys used, so
// Warn would then complain about every key. That is documented; this test pins the behaviour so it is
// not a surprise.
func TestRawDoesNotMarkKeysUsed(t *testing.T) {
	var raw map[string]any
	if err := json.Unmarshal([]byte(`{"anything":{"nested":true}}`), &raw); err != nil {
		t.Fatal(err)
	}
	s := NewSettings(raw)
	if s.Raw()["anything"] == nil {
		t.Fatal("Raw returned nothing")
	}
	if len(s.Unknown()) != 1 {
		t.Fatal("Raw must not mark keys used, or Warn would silently pass")
	}
}

// Durations accept "30", "30s" and "2m" so an author does not have to know which form the plugin wants.
func TestDurationsAcceptSecondsAndSuffixes(t *testing.T) {
	var raw map[string]any
	if err := json.Unmarshal([]byte(`{"plain":30,"secs":"30s","mins":"2m"}`), &raw); err != nil {
		t.Fatal(err)
	}
	s := NewSettings(raw)
	if got := s.DurationSeconds("plain", 0); got != 30 {
		t.Errorf("plain = %d", got)
	}
	if got := s.DurationSeconds("secs", 0); got != 30 {
		t.Errorf("secs = %d", got)
	}
	if got := s.DurationSeconds("mins", 0); got != 120 {
		t.Errorf("mins = %d", got)
	}
}

// A Settings value must marshal as the settings themselves, so it can sit inside a dump.
func TestSettingsMarshalAsTheirRawForm(t *testing.T) {
	var raw map[string]any
	if err := json.Unmarshal([]byte(`{"depth":3}`), &raw); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(NewSettings(raw))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"depth":3`) {
		t.Fatalf("marshalled as %s", b)
	}
	if b, err := json.Marshal((*Settings)(nil)); err != nil || string(b) != "null" {
		t.Fatalf("nil marshalled as %s, %v", b, err)
	}
}
