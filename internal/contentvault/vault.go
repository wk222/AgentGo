// Package contentvault is the kernel's content-addressed vault: a tool that
// vets or finalizes a piece of text seals it and hands out a reference; the
// tool that consumes it takes only the reference and gets back exactly the
// sealed bytes. The model never re-transcribes the content — and a model
// transcription of a long report drifts (a space, a digit, a full-width
// comma), which is why copying through the model was the most common way
// exact-content flows broke.
//
// A reference carries its minter: cref:<minter>:<sha256>. The minter is the
// Go-side identity of the sealing tool, never something the model can claim —
// so a consumer that demands refs minted by "lint" cannot be satisfied by the
// model sealing unvetted text itself. That is the capability half of the
// design: proof the content passed through the required hands.
package contentvault

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// DefaultTTL is how long a sealed entry lives. Matches the production-tuned
// window of the flow this generalizes: a vetted draft is sent within hours.
const DefaultTTL = 3 * time.Hour

const RefPrefix = "cref:"

var (
	refPattern  = regexp.MustCompile(`^cref:([a-z0-9_-]+):([0-9a-f]{64})$`)
	minterClean = regexp.MustCompile(`[^a-z0-9_-]+`)
)

// Entry is one sealed piece of content.
type Entry struct {
	Ref     string    `json:"ref"`
	Minter  string    `json:"minter"`
	Content string    `json:"content"`
	At      time.Time `json:"at"`
}

// Vault keeps sealed content on disk so entries survive a restart: a draft
// vetted before the app closed is still sendable after it opens again.
type Vault struct {
	mu  sync.Mutex
	dir string
	ttl time.Duration
	now func() time.Time
}

// New opens the vault rooted at dir (created if missing).
func New(dir string) (*Vault, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return &Vault{dir: dir, ttl: DefaultTTL, now: time.Now}, nil
}

// SetTTL overrides the lifetime, mostly for tests.
func (v *Vault) SetTTL(d time.Duration) { v.ttl = d }

// Mint seals content under the minter's name and returns the reference. The
// minter string is normalized to lowercase so "Lint" and "lint" are one.
func (v *Vault) Mint(_ context.Context, minter, content string) (string, error) {
	m := normalizeMinter(minter)
	if m == "" {
		return "", fmt.Errorf("minter 身份不能为空")
	}
	if content == "" {
		return "", fmt.Errorf("空内容没有可封存的必要")
	}
	sum := sha256.Sum256([]byte(m + "\x00" + content))
	ref := RefPrefix + m + ":" + hex.EncodeToString(sum[:])
	e := Entry{Ref: ref, Minter: m, Content: content, At: v.now()}
	raw, _ := json.Marshal(e)

	v.mu.Lock()
	defer v.mu.Unlock()
	if err := os.WriteFile(v.path(sum), raw, 0o600); err != nil {
		return "", err
	}
	return ref, nil
}

// Resolve returns the content behind a reference — but only when the minter
// is one the caller accepts. Unknown, expired, or wrong-minter references all
// fail closed with the same kind of error, so a consumer learns nothing by
// probing.
func (v *Vault) Resolve(_ context.Context, ref string, acceptMinters ...string) (string, error) {
	minter, sum, err := parseRef(ref)
	if err != nil {
		return "", err
	}
	if len(acceptMinters) > 0 {
		ok := false
		for _, a := range acceptMinters {
			if normalizeMinter(a) == minter {
				ok = true
				break
			}
		}
		if !ok {
			return "", fmt.Errorf("这张回执不是由认可的环节签发的")
		}
	}

	v.mu.Lock()
	defer v.mu.Unlock()
	raw, err := os.ReadFile(v.path(sum))
	if err != nil {
		return "", fmt.Errorf("回执不存在或已过期；内容需要重新经过签发环节")
	}
	var e Entry
	if err := json.Unmarshal(raw, &e); err != nil {
		return "", fmt.Errorf("回执损坏")
	}
	if v.now().Sub(e.At) > v.ttl {
		_ = os.Remove(v.path(sum))
		return "", fmt.Errorf("回执已过期（%v）；内容需要重新经过签发环节", v.ttl)
	}
	// The hash covers minter+content; a file that does not match its own key
	// is corruption, not content.
	if sha256.Sum256([]byte(e.Minter+"\x00"+e.Content)) != sum {
		return "", fmt.Errorf("回执内容完整性校验失败")
	}
	return e.Content, nil
}

// Sweep drops expired entries; cheap enough to run on a slow timer.
func (v *Vault) Sweep() {
	v.mu.Lock()
	defer v.mu.Unlock()
	ents, err := os.ReadDir(v.dir)
	if err != nil {
		return
	}
	for _, ent := range ents {
		raw, err := os.ReadFile(filepath.Join(v.dir, ent.Name()))
		if err != nil {
			continue
		}
		var e Entry
		if json.Unmarshal(raw, &e) != nil || v.now().Sub(e.At) > v.ttl {
			_ = os.Remove(filepath.Join(v.dir, ent.Name()))
		}
	}
}

// IsRef reports whether the string is a well-formed reference.
func IsRef(s string) bool { return refPattern.MatchString(strings.TrimSpace(s)) }

func normalizeMinter(m string) string {
	return minterClean.ReplaceAllString(strings.ToLower(strings.TrimSpace(m)), "")
}

func parseRef(ref string) (minter string, sum [32]byte, err error) {
	g := refPattern.FindStringSubmatch(strings.TrimSpace(ref))
	if g == nil {
		return minter, sum, fmt.Errorf("不是一张有效的回执（形如 cref:<环节>:<摘要>）")
	}
	b, derr := hex.DecodeString(g[2])
	if derr != nil || len(b) != 32 {
		return minter, sum, fmt.Errorf("回执摘要损坏")
	}
	copy(sum[:], b)
	return g[1], sum, nil
}

func (v *Vault) path(sum [32]byte) string {
	return filepath.Join(v.dir, hex.EncodeToString(sum[:])+".json")
}
