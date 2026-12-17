package imagegen

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

// Meta is the note kept next to every generated picture: enough to find it again, to explain where it came from, and
// to say it is AI-made when it goes into a document.
type Meta struct {
	Source        string `json:"source"` // always "generated"
	Provider      string `json:"provider"`
	Model         string `json:"model"`
	Size          string `json:"size"` // as asked for; Width and Height are what came back
	Prompt        string `json:"prompt"`
	RevisedPrompt string `json:"revised_prompt,omitempty"`
	CacheKey      string `json:"cache_key"`
	File          string `json:"file"` // the picture's file name, in the same folder
	SHA256        string `json:"sha256"`
	Bytes         int    `json:"bytes"`
	Width         int    `json:"width"`
	Height        int    `json:"height"`
	CreatedAt     string `json:"created_at"`
}

// CacheKey is what makes two requests the same one: the same provider, model, size and prompt give the same picture
// as far as the caller is concerned, and are not paid for twice. The size is the one asked for, not the one that came back.
func CacheKey(provider, model, size, prompt string) string {
	h := sha256.New()
	for _, part := range []string{provider, model, size, strings.TrimSpace(prompt)} {
		h.Write([]byte(part))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Store keeps pictures in one folder as <sha8>-<slug>.<ext> with <sha8>-<slug>.json beside each. sha8 is the start of
// the SHA-256 of the picture's bytes, so the same picture never takes two names.
type Store struct {
	// Dir is the absolute path of the folder (the workspace's assets folder); it is created on the first save.
	Dir string
}

// Find returns the note and picture path of an earlier result for key. A note whose picture is gone does not count.
func (s Store) Find(key string) (Meta, string, bool) {
	notes, _ := filepath.Glob(filepath.Join(s.Dir, "*.json"))
	for _, note := range notes {
		raw, err := os.ReadFile(note)
		if err != nil {
			continue
		}
		var m Meta
		if json.Unmarshal(raw, &m) != nil || m.CacheKey != key || m.File == "" || m.Source != "generated" {
			continue
		}
		pic := filepath.Join(s.Dir, filepath.Base(m.File))
		if st, err := os.Stat(pic); err == nil && !st.IsDir() {
			return m, pic, true
		}
	}
	return Meta{}, "", false
}

// Save writes the picture and its note, the note last: a note always has a picture. m carries what the caller knows
// (provider, model, size, prompt, key); the rest is filled in here. It returns the picture's absolute path and the note.
func (s Store) Save(p *Picture, m Meta) (string, Meta, error) {
	if p == nil || len(p.Data) == 0 {
		return "", Meta{}, errors.New("no picture to save")
	}
	sum := sha256.Sum256(p.Data)
	full := hex.EncodeToString(sum[:])
	m.Source, m.SHA256, m.Bytes, m.Width, m.Height = "generated", full, len(p.Data), p.Width, p.Height
	m.RevisedPrompt = p.RevisedPrompt
	m.CreatedAt = time.Now().UTC().Format(time.RFC3339)
	m.File = full[:8] + "-" + Slug(m.Prompt) + "." + p.Ext
	pic := filepath.Join(s.Dir, m.File)
	if err := os.MkdirAll(s.Dir, 0o755); err != nil {
		return "", Meta{}, err
	}
	if err := writeAtomic(pic, p.Data); err != nil {
		return "", Meta{}, err
	}
	note, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return "", Meta{}, err
	}
	if err := writeAtomic(strings.TrimSuffix(pic, filepath.Ext(pic))+".json", append(note, '\n')); err != nil {
		return "", Meta{}, err
	}
	return pic, m, nil
}

// Slug is a short file-name piece from the prompt: lower-case ASCII letters and digits joined by dashes, at most 24
// characters. A prompt with none (a Chinese one, say) is called "image"; the hash in front keeps names apart.
func Slug(prompt string) string {
	var b strings.Builder
	dash := true
	for _, r := range strings.ToLower(prompt) {
		if utf8.RuneLen(r) == 1 && (r >= 'a' && r <= 'z' || r >= '0' && r <= '9') {
			b.WriteRune(r)
			dash = false
		} else if !dash {
			b.WriteByte('-')
			dash = true
		}
		if b.Len() >= 24 {
			break
		}
	}
	if s := strings.Trim(b.String(), "-"); s != "" {
		return s
	}
	return "image"
}

func writeAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".imagegen-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if werr != nil || cerr != nil {
		_ = os.Remove(name)
		return errors.Join(werr, cerr)
	}
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return err
	}
	return nil
}
