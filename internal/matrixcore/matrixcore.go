// Package matrixcore is the deterministic kernel beneath App Matrix orchestration.
//
// It answers three questions before and after a coordinator run, and it answers
// them without calling a model: may this event start a run (admission), what
// chain does the run belong to (lineage), and what happened (ledger). The LLM
// coordinator stays a role that proposes; the kernel is what admits, bounds and
// records it, so a coordinator that produces work faster than it finishes it
// cannot turn the matrix into a loop.
//
// The kernel deliberately holds no editable surface: nothing here reads or
// writes AGENTS.md or skills, and no improver may change these rules. A gate
// that could widen itself would stop bounding anything.
package matrixcore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Event is the part of a capability event the kernel needs. It mirrors
// capability.Event without importing it, so this package stays dependency-free.
type Event struct {
	Type      string
	Source    string
	SessionID string
	Payload   map[string]string
}

// Identity is one event reduced to the content that decides whether it is the
// same event as another. Timestamps and run ids are not part of it: two
// publications of the same workflow output are the same event and must not be
// run twice.
func Identity(ev Event) string {
	keys := make([]string, 0, len(ev.Payload))
	for k := range ev.Payload {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	h := sha256.New()
	for _, part := range []string{ev.Type, ev.Source, ev.SessionID} {
		h.Write([]byte(part))
		h.Write([]byte{0})
	}
	for _, k := range keys {
		h.Write([]byte(k))
		h.Write([]byte{0})
		h.Write([]byte(ev.Payload[k]))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// Origin says where the work came from. Depth 0 is a person's action or a
// capability event nobody in the matrix produced; depth n+1 is what a run at
// depth n published. The chain is what stops self-amplification.
type Origin struct {
	EventID string
	RootID  string
	Depth   int
}

// Next returns the origin of anything a run started with o publishes.
func (o Origin) Next() Origin {
	root := o.RootID
	if root == "" {
		root = o.EventID
	}
	return Origin{EventID: "", RootID: root, Depth: o.Depth + 1}
}

type originKey struct{}

// WithOrigin attaches an origin to ctx. Handlers that publish capability events
// read it back to stamp what they publish.
func WithOrigin(ctx context.Context, o Origin) context.Context {
	return context.WithValue(ctx, originKey{}, o)
}

// OriginFrom returns the origin on ctx, or a depth-0 origin without an id.
func OriginFrom(ctx context.Context) Origin {
	o, _ := ctx.Value(originKey{}).(Origin)
	if o.RootID == "" {
		o.RootID = o.EventID
	}
	return o
}

// KernelConfig bounds one matrix. A zero MaxDepth means only direct events; a
// zero run or token budget means unlimited; a DedupWindow <= 0 defaults to ten
// minutes. The caps are per chain (per originating event): they bound one
// cascade's width, not the whole process.
type KernelConfig struct {
	MaxDepth          int
	DedupWindow       time.Duration
	MaxRunsPerChain   int
	MaxTokensPerChain int
}

// Errors an admission can return. Callers treat all of them as "do not run",
// but they mean different things and are recorded apart.
var (
	ErrDuplicate   = errors.New("matrix: this event already ran")
	ErrTooDeep     = errors.New("matrix: follow-up chain is too deep")
	ErrBusy        = errors.New("matrix: a coordinator run already holds this session")
	ErrRunBudget   = errors.New("matrix: this chain has already used its run budget")
	ErrTokenBudget = errors.New("matrix: this chain has already used its token budget")
)

// chainState is what one follow-up chain has spent so far. last drives window
// pruning: a chain nobody touches for a window forgets its budget, the same way
// a deduped event id does.
type chainState struct {
	runs   int
	tokens int64
	last   time.Time
}

// Gate decides which events may start a run.
type Gate struct {
	mu       sync.Mutex
	cfg      KernelConfig
	seen     map[string]time.Time
	inflight map[string]bool
	chains   map[string]chainState
	now      func() time.Time
}

// NewGate bounds follow-up chains per cfg. Depth is clamped at "only direct
// events"; the dedup window defaults to ten minutes, which is longer than any
// single orchestration should take.
func NewGate(cfg KernelConfig) *Gate {
	if cfg.MaxDepth < 0 {
		cfg.MaxDepth = 0
	}
	if cfg.DedupWindow <= 0 {
		cfg.DedupWindow = 10 * time.Minute
	}
	return &Gate{
		cfg:      cfg,
		seen:     map[string]time.Time{},
		inflight: map[string]bool{},
		chains:   map[string]chainState{},
		now:      time.Now,
	}
}

// Ticket is held for the life of one admitted run. Release is idempotent: the
// defer that frees a finished run and the resume that frees a paused one may
// both reach it.
type Ticket struct {
	EventID string
	RootID  string
	Depth   int

	gate    *Gate
	session string
	once    sync.Once
}

// Release frees the session for the next run. Safe to call more than once.
func (t *Ticket) Release() {
	if t == nil || t.gate == nil {
		return
	}
	t.once.Do(func() {
		t.gate.mu.Lock()
		delete(t.gate.inflight, t.session)
		t.gate.mu.Unlock()
	})
}

// Admit returns a ticket, or the reason the run must not start. The event id is
// remembered on success only, so a run that failed to start can be retried.
// The run and token budgets are per chain: a coordinator that publishes many
// distinct events still meets a wall once its chain has spent them.
func (g *Gate) Admit(sessionID string, o Origin) (*Ticket, error) {
	if g == nil {
		return &Ticket{EventID: o.EventID, RootID: o.RootID, Depth: o.Depth}, nil
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		sessionID = "matrix"
	}
	root := o.RootID
	if root == "" {
		root = o.EventID
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.forgetLocked()
	if o.Depth > g.cfg.MaxDepth {
		return nil, ErrTooDeep
	}
	if o.EventID != "" {
		if _, dup := g.seen[o.EventID]; dup {
			return nil, ErrDuplicate
		}
	}
	st := g.chains[root]
	if g.cfg.MaxRunsPerChain > 0 && st.runs >= g.cfg.MaxRunsPerChain {
		return nil, ErrRunBudget
	}
	if g.cfg.MaxTokensPerChain > 0 && st.tokens >= int64(g.cfg.MaxTokensPerChain) {
		return nil, ErrTokenBudget
	}
	if g.inflight[sessionID] {
		return nil, ErrBusy
	}
	g.inflight[sessionID] = true
	if o.EventID != "" {
		g.seen[o.EventID] = g.now()
	}
	st.runs++
	st.last = g.now()
	g.chains[root] = st
	return &Ticket{EventID: o.EventID, RootID: root, Depth: o.Depth, gate: g, session: sessionID}, nil
}

// forgetLocked drops entries older than the window. Callers hold g.mu.
func (g *Gate) forgetLocked() {
	cutoff := g.now().Add(-g.cfg.DedupWindow)
	for id, at := range g.seen {
		if at.Before(cutoff) {
			delete(g.seen, id)
		}
	}
	for root, st := range g.chains {
		if st.last.Before(cutoff) {
			delete(g.chains, root)
		}
	}
}

// AddChainTokens records model tokens spent by a run of chain root. Called as
// usage lands, possibly from the stream-drain goroutine, so it locks. The next
// admission of that chain is what refuses on a used-up budget.
func (g *Gate) AddChainTokens(root string, tokens int) {
	if g == nil || root == "" || tokens <= 0 {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.forgetLocked()
	st := g.chains[root]
	st.tokens += int64(tokens)
	st.last = g.now()
	g.chains[root] = st
}

// Inflight reports whether a session currently holds the gate. The desktop uses
// it to say "this session is busy" instead of starting a second run.
func (g *Gate) Inflight(sessionID string) bool {
	if g == nil {
		return false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.inflight[sessionID]
}

// Chain tags on a capability event's payload. They are how an event published
// inside a matrix-governed run tells the kernel which chain it belongs to;
// without them every event is born at depth 0, a chain of follow-ups never
// deepens, and the depth limit can never fire.
const (
	KeyRoot  = "matrix_root"
	KeyDepth = "matrix_depth"
)

// StampOrigin writes the chain tags into payload when o carries a root, and
// returns the map to publish. A zero origin stamps nothing: an event from a
// plain human-driven run has no chain to belong to and starts one.
func StampOrigin(o Origin, payload map[string]string) map[string]string {
	if payload == nil {
		payload = map[string]string{}
	}
	if o.RootID == "" {
		return payload
	}
	payload[KeyRoot] = o.RootID
	payload[KeyDepth] = strconv.Itoa(o.Depth)
	return payload
}

// OriginFromPayload reads the chain tags back off an event. ok is false when
// the event was not published from inside a matrix-governed run.
func OriginFromPayload(payload map[string]string) (Origin, bool) {
	root := payload[KeyRoot]
	if root == "" {
		return Origin{}, false
	}
	depth, err := strconv.Atoi(payload[KeyDepth])
	if err != nil || depth < 0 {
		return Origin{RootID: root}, true
	}
	return Origin{RootID: root, Depth: depth}, true
}
