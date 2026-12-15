package skills

import (
	"path/filepath"
	"strings"
	"sync"
	"unicode/utf8"
)

// Skill is a dynamically loaded workspace skill (SKILL.md).
type Skill struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Path        string `json:"path"`
	Description string `json:"description"`
	Scope       string `json:"scope"`
	Content     string `json:"content,omitempty"`
	// Dir is the folder of a workspace skill (empty for built-in ones); its scripts and references live there.
	Dir         string   `json:"dir,omitempty"`
	Requires    Requires `json:"requires"`
	Credentials []string `json:"credentials,omitempty"` // names only
	// Models names the model classes this skill is written for; empty means any.
	Models []string `json:"models,omitempty"`
	// UserInvocable is nil unless the front matter said otherwise; nil means a person may pick it.
	UserInvocable *bool `json:"user_invocable,omitempty"`
	// DisableModelInvocation keeps the model from loading it (activate_skill refuses).
	DisableModelInvocation bool `json:"disable_model_invocation,omitempty"`
}

// UserMayInvoke reports whether a person may pick this skill. A skill that says
// nothing about it is invocable.
func (s Skill) UserMayInvoke() bool { return s.UserInvocable == nil || *s.UserInvocable }

// ModelMayInvoke reports whether a model of the given class may load this skill.
// An empty class means the runtime does not declare one, so nothing is filtered.
func (s Skill) ModelMayInvoke(modelClass string) bool {
	if s.DisableModelInvocation {
		return false
	}
	class := strings.TrimSpace(modelClass)
	if class == "" || len(s.Models) == 0 {
		return true
	}
	for _, m := range s.Models {
		if strings.EqualFold(strings.TrimSpace(m), class) {
			return true
		}
	}
	return false
}

// Loader scans workspace/skills and .cursor/skills for SKILL.md files, then the
// extra sources (see SetSources), and adds the skills built into the program.
// When two places define a skill of the same name the first of those wins.
type Loader struct {
	mu     sync.RWMutex
	root   string
	skills map[string]Skill

	credFile string   // see SetCredentialFile
	sources  []Source // see SetSources

	usageFile string     // see SetUsageFile
	useMu     sync.Mutex // serialises writes of the usage file
}

func NewLoader(workspaceRoot string) *Loader {
	return &Loader{root: workspaceRoot, skills: make(map[string]Skill)}
}

// Root is the workspace folder the loader scans.
func (l *Loader) Root() string { return l.root }

func (l *Loader) Reload() []Skill {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.skills = make(map[string]Skill)
	// The first definition of a name stays: the workspace, then the extra sources in
	// the order given, then what ships with the program. Of the two workspace folders
	// .cursor/skills comes first, as it always has.
	merge := func(found map[string]Skill) {
		for id, s := range found {
			if _, taken := l.skills[id]; !taken {
				l.skills[id] = s
			}
		}
	}
	merge(scanDeep(filepath.Join(l.root, ".cursor", "skills"), ScopeWorkspace))
	merge(scanDeep(filepath.Join(l.root, "skills"), ScopeWorkspace))
	for _, src := range l.sources {
		merge(scanShallow(src.Dir, src.Scope))
	}
	for _, s := range builtinSkills() {
		if _, taken := l.skills[s.ID]; !taken {
			l.skills[s.ID] = s
		}
	}
	out := make([]Skill, 0, len(l.skills))
	for _, s := range l.skills {
		out = append(out, s)
	}
	return out
}

func (l *Loader) Get(id string) (Skill, bool) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	s, ok := l.skills[id]
	return s, ok
}

func (l *Loader) List() []Skill {
	l.mu.RLock()
	defer l.mu.RUnlock()
	out := make([]Skill, 0, len(l.skills))
	for _, s := range l.skills {
		out = append(out, s)
	}
	return out
}

func (l *Loader) ContextBlock(activeIDs []string) string {
	l.mu.RLock()
	defer l.mu.RUnlock()
	var b strings.Builder
	for _, id := range activeIDs {
		s, ok := l.skills[id]
		if !ok {
			continue
		}
		b.WriteString("\n## Skill: ")
		b.WriteString(s.Name)
		b.WriteString("\n")
		if len(s.Content) > MaxContextBytes {
			b.WriteString(ClipUTF8(s.Content, MaxContextBytes))
			b.WriteString("\n…(truncated)\n")
		} else {
			b.WriteString(s.Content)
		}
		b.WriteString("\n")
	}
	return b.String()
}

// MaxContextBytes caps how much of one skill is put into the model's context.
// Chinese text takes three bytes a character, so the cap has to be generous.
const MaxContextBytes = 16000

// ClipUTF8 cuts s to at most n bytes without splitting a character.
func ClipUTF8(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

func firstParagraph(s string) string {
	lines := strings.Split(s, "\n")
	var b strings.Builder
	for _, ln := range lines {
		ln = strings.TrimSpace(ln)
		if ln == "" || strings.HasPrefix(ln, "#") {
			if b.Len() > 0 {
				break
			}
			continue
		}
		if b.Len() > 0 {
			b.WriteString(" ")
		}
		b.WriteString(ln)
		if b.Len() > 200 {
			break
		}
	}
	return b.String()
}
