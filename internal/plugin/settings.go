package plugin

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Settings are one plugin's entry in the manifest, passed through as plain JSON because the manifest
// must survive a version change: a file that mentions a setting this build never heard of should not
// fail to load, and the plugin that does know the key should not have to agree with the file about
// its type ahead of time.
//
// The price of that is every read has to be a checked read, which is what this type is for. Reading a
// setting is not the same as reading a Go map: a wrong type, a misspelled key and an absent key are
// three different situations, and the difference between "you typed 3 where a string was needed" and
// "there is no such setting" is the difference between a bug report and a lookup miss.
//
// A plugin declares what it understands:
//
//	s := plugin.NewSettings(m.Settings("rekit"))
//	depth := s.Int("depth", 2)          // absent or wrong type -> 2
//	s.Warn()                            // names the keys that were not used
//
// Warn exists because the most common manifest mistake is a misspelled key. Without it the manifest
// says depth: 3, the plugin uses 2, and nothing says why.

// Settings wraps a plugin's manifest settings.
type Settings struct {
	raw map[string]any
	// used records which keys the plugin actually read, so Unknown can name the rest.
	used map[string]struct{}
	// problems records a key that was present but could not be used, e.g. a string where a number
	// was needed. It is separate from Unknown because the fix is different: change the value versus
	// remove the key.
	problems []string
}

// NewSettings wraps one plugin's settings. A nil map is a plugin with no settings, which reads as
// "every key absent" rather than as an error.
func NewSettings(raw map[string]any) *Settings {
	return &Settings{raw: raw, used: map[string]struct{}{}}
}

// Has reports whether the key is present, without marking it used. It is for a plugin that wants to
// describe its own settings list.
func (s *Settings) Has(key string) bool {
	if s == nil {
		return false
	}
	_, ok := s.raw[key]
	return ok
}

// Int reads an integer setting. JSON numbers arrive as float64, so a plain 3 must read as 3; a value
// that is present but is not a number is recorded as a problem and the default is returned.
func (s *Settings) Int(key string, def int) int {
	if s == nil {
		return def
	}
	v, ok := s.raw[key]
	if !ok {
		return def
	}
	s.used[key] = struct{}{}
	switch n := v.(type) {
	case float64:
		// JSON has one number type; a value with a fraction is a mistake for an int setting, and
		// truncating it silently would make "depth: 2.7" mean 2 with nothing said.
		if n != float64(int(n)) {
			s.problems = append(s.problems, fmt.Sprintf("%s: %v is not a whole number", key, n))
			return def
		}
		return int(n)
	case int:
		return n
	case string:
		// A number written as a string is common in hand-edited files and harmless to accept.
		if parsed, err := strconv.Atoi(strings.TrimSpace(n)); err == nil {
			return parsed
		}
	}
	s.problems = append(s.problems, fmt.Sprintf("%s: %v is not a number", key, v))
	return def
}

// Bool reads a boolean. Strings "1"/"0"/"true"/"false" are accepted for the same reason as numbers in
// strings: people edit these files by hand.
func (s *Settings) Bool(key string, def bool) bool {
	if s == nil {
		return def
	}
	v, ok := s.raw[key]
	if !ok {
		return def
	}
	s.used[key] = struct{}{}
	switch b := v.(type) {
	case bool:
		return b
	case string:
		switch strings.ToLower(strings.TrimSpace(b)) {
		case "1", "true", "yes", "on":
			return true
		case "0", "false", "no", "off":
			return false
		}
	case float64:
		return b != 0
	}
	s.problems = append(s.problems, fmt.Sprintf("%s: %v is not a boolean", key, v))
	return def
}

// String reads a string. Any scalar is rendered as text, because a setting like "port": 8080 is more
// likely a string the author forgot to quote than a type error worth refusing.
func (s *Settings) String(key, def string) string {
	if s == nil {
		return def
	}
	v, ok := s.raw[key]
	if !ok {
		return def
	}
	s.used[key] = struct{}{}
	switch str := v.(type) {
	case string:
		return str
	case float64:
		return strconv.FormatFloat(str, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(str)
	case nil:
		return def
	}
	s.problems = append(s.problems, fmt.Sprintf("%s: %v is not text", key, v))
	return def
}

// Strings reads a list of strings. A single string is accepted as a one-element list, because a
// setting that usually has one value is often written as one.
func (s *Settings) Strings(key string, def []string) []string {
	if s == nil {
		return def
	}
	v, ok := s.raw[key]
	if !ok {
		return def
	}
	s.used[key] = struct{}{}
	switch list := v.(type) {
	case []any:
		out := make([]string, 0, len(list))
		for _, item := range list {
			if str, ok := item.(string); ok {
				out = append(out, str)
				continue
			}
			s.problems = append(s.problems, fmt.Sprintf("%s: %v is not a list of text", key, item))
			return def
		}
		return out
	case []string:
		return list
	case string:
		if strings.TrimSpace(list) == "" {
			return nil
		}
		parts := strings.Split(list, ",")
		out := make([]string, 0, len(parts))
		for _, p := range parts {
			if trimmed := strings.TrimSpace(p); trimmed != "" {
				out = append(out, trimmed)
			}
		}
		return out
	}
	s.problems = append(s.problems, fmt.Sprintf("%s: %v is not a list", key, v))
	return def
}

// Duration reads a duration in seconds. It is separate from Int so a plugin that wants "30s" does not
// have to know whether the author wrote 30 or "30s".
func (s *Settings) DurationSeconds(key string, def int) int {
	if s == nil {
		return def
	}
	if raw, ok := s.raw[key]; ok {
		if str, isStr := raw.(string); isStr {
			if d, err := parseDurationLoose(str); err == nil {
				s.used[key] = struct{}{}
				return int(d / 1e9)
			}
		}
	}
	return s.Int(key, def)
}

// parseDurationLoose accepts "30", "30s", "2m", "1h" without importing time into the caller.
func parseDurationLoose(s string) (time.Duration, error) {
	s = strings.TrimSpace(strings.ToLower(s))
	if s == "" {
		return 0, fmt.Errorf("empty")
	}
	mult := time.Second
	switch {
	case strings.HasSuffix(s, "ms"):
		mult, s = time.Millisecond, strings.TrimSuffix(s, "ms")
	case strings.HasSuffix(s, "s"):
		mult, s = time.Second, strings.TrimSuffix(s, "s")
	case strings.HasSuffix(s, "m"):
		mult, s = time.Minute, strings.TrimSuffix(s, "m")
	case strings.HasSuffix(s, "h"):
		mult, s = time.Hour, strings.TrimSuffix(s, "h")
	}
	n, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil {
		return 0, err
	}
	return time.Duration(n * float64(mult)), nil
}

// Unknown lists the keys the plugin never read, sorted. A misspelled key is the most common manifest
// mistake, and it is invisible without this: the manifest says depth, the plugin reads depht, and the
// value is silently ignored.
func (s *Settings) Unknown() []string {
	if s == nil {
		return nil
	}
	var out []string
	for key := range s.raw {
		if _, ok := s.used[key]; !ok {
			out = append(out, key)
		}
	}
	sort.Strings(out)
	return out
}

// Problems lists the keys that were present, were read, and could not be used. Unlike Unknown, each of
// these is a value the author meant to have an effect.
func (s *Settings) Problems() []string {
	if s == nil {
		return nil
	}
	return append([]string(nil), s.problems...)
}

// Warn renders the two complaints the manifest can cause, for a plugin to log once at startup. It
// returns "" when there is nothing to say.
func (s *Settings) Warn() string {
	if s == nil {
		return ""
	}
	var parts []string
	if p := s.Problems(); len(p) > 0 {
		parts = append(parts, "ignored values: "+strings.Join(p, "; "))
	}
	if u := s.Unknown(); len(u) > 0 {
		parts = append(parts, "unknown keys: "+strings.Join(u, ", "))
	}
	return strings.Join(parts, " | ")
}

// Raw returns the underlying map for a plugin that needs something this type does not cover. Reading
// through it does not mark keys used, so a plugin that does this should not also call Warn.
func (s *Settings) Raw() map[string]any {
	if s == nil {
		return nil
	}
	return s.raw
}

// MarshalJSON keeps a Settings value out of a dump in its raw form.
func (s *Settings) MarshalJSON() ([]byte, error) {
	if s == nil || s.raw == nil {
		return []byte("null"), nil
	}
	return json.Marshal(s.raw)
}
