package matrixcore

import (
	"strings"
	"sync"
)

// Kernel is the deterministic part of the matrix: the gate that admits a run,
// the ledger that records it, and the parking lot for runs waiting on a person.
//
// It is built once and shared by every capability event, because the limits it
// enforces are about the process as a whole: two coordinators running at the
// same time on one session share a checkpoint id, so the second one silently
// overwrites the first one's resume point. One ticket per session is what keeps
// that from happening.
type Kernel struct {
	gate   *Gate
	ledger *Ledger
	cfg    KernelConfig

	mu     sync.Mutex
	parked map[string]*Ticket
}

// NewKernel builds a kernel rooted at dataDir ("" disables the ledger).
func NewKernel(dataDir string, cfg KernelConfig) *Kernel {
	return &Kernel{
		gate:   NewGate(cfg),
		ledger: NewLedger(dataDir),
		cfg:    cfg,
		parked: map[string]*Ticket{},
	}
}

// Limits returns the config the kernel was built with (zero for a nil kernel).
func (k *Kernel) Limits() KernelConfig {
	if k == nil {
		return KernelConfig{}
	}
	return k.cfg
}

// AddChainTokens records model tokens spent by a run of one chain, so the next
// admission of that chain can be refused once its budget is used up. Spent
// tokens alone never refuse anything: the check happens at admission, when
// there is something to refuse.
func (k *Kernel) AddChainTokens(root string, tokens int) {
	if k == nil {
		return
	}
	k.gate.AddChainTokens(root, tokens)
}

// Gate exposes the admission gate (nil-safe methods on Gate).
func (k *Kernel) Gate() *Gate {
	if k == nil {
		return nil
	}
	return k.gate
}

// Ledger exposes the ledger; a nil kernel gets a disabled ledger so callers
// never need a nil check before appending.
func (k *Kernel) Ledger() *Ledger {
	if k == nil {
		return nil
	}
	return k.ledger
}

// Admit asks the gate for a ticket for sessionID.
func (k *Kernel) Admit(sessionID string, o Origin) (*Ticket, error) {
	if k == nil {
		return &Ticket{EventID: o.EventID, RootID: o.RootID, Depth: o.Depth}, nil
	}
	return k.gate.Admit(sessionID, o)
}

// Park hands a ticket to the kernel for the life of a paused run. The session
// stays held until Resume, so a capability event that arrives while a person is
// deciding does not overwrite the checkpoint the decision will resume.
func (k *Kernel) Park(sessionID string, t *Ticket) {
	if k == nil || t == nil {
		return
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		sessionID = "matrix"
	}
	k.mu.Lock()
	k.parked[sessionID] = t
	k.mu.Unlock()
}

// Resume frees a parked session. It is a no-op when nothing was parked, so a
// resume that arrives without a kernel (a CLI run, a test) is not an error.
func (k *Kernel) Resume(sessionID string) {
	if k == nil {
		return
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		sessionID = "matrix"
	}
	k.mu.Lock()
	t := k.parked[sessionID]
	delete(k.parked, sessionID)
	k.mu.Unlock()
	if t != nil {
		t.Release()
	}
}

// Parked reports whether a session is waiting for a decision.
func (k *Kernel) Parked(sessionID string) bool {
	if k == nil {
		return false
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	_, ok := k.parked[sessionID]
	return ok
}

// RecordRefusal writes what the gate said and why. The reason string is the
// error text, so the ledger says which rule fired in words a person can read.
func (k *Kernel) RecordRefusal(o Origin, evType, source, sessionID string, err error) {
	if k == nil {
		return
	}
	reason := "refused"
	if err != nil {
		reason = err.Error()
	}
	_ = k.ledger.Append(Record{
		EventID:   o.EventID,
		RootID:    o.RootID,
		Depth:     o.Depth,
		EventType: evType,
		Source:    source,
		SessionID: sessionID,
		Outcome:   OutcomeRefused,
		Reason:    reason,
	})
}
