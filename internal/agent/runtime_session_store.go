package agent

import (
	"agentgo/internal/sessions"
	"context"
	"errors"
	"fmt"
	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/schema"
	"github.com/google/uuid"
	"strings"
	"sync"
	"time"
)

// runtimeSessionStore adapts the host's transactional SQLite storage to the
// official Eino event contract. Chat messages remain a UI transcript only.
type runtimeSessionStore struct {
	store      *sessions.Store
	scope      string
	serializer schema.Serializer
	// forgotten marks conversations that were deleted while their run was still
	// unwinding; appends for them are dropped instead of leaving an orphan log.
	forgottenMu  sync.Mutex
	forgottenIDs map[string]bool
}

// ForgetSession makes further appends for a deleted conversation no-ops. A run
// that could not be stopped in time keeps emitting events; without this they
// would outlive the rows they describe.
func (s *runtimeSessionStore) ForgetSession(sid string) {
	clean := strings.TrimPrefix(strings.TrimSpace(sid), "agentic:")
	if clean == "" {
		return
	}
	s.forgottenMu.Lock()
	defer s.forgottenMu.Unlock()
	if s.forgottenIDs == nil {
		s.forgottenIDs = make(map[string]bool)
	}
	if len(s.forgottenIDs) >= 1024 {
		// Long-lived process, many deleted conversations: drop the oldest memory
		// rather than grow without bound. Ids are never reused.
		s.forgottenIDs = make(map[string]bool)
	}
	s.forgottenIDs[clean] = true
}

func (s *runtimeSessionStore) forgotten(sid string) bool {
	s.forgottenMu.Lock()
	defer s.forgottenMu.Unlock()
	return s.forgottenIDs[sid]
}

// ForgetSession drops a deleted conversation from this runner's bookkeeping:
// queued host lines and the tombstone that stops late event writes.
func (r *Runner) ForgetSession(sessionID string) {
	if r == nil {
		return
	}
	r.ForgetConversationLines(sessionID)
	if r.runtimeSessions != nil {
		r.runtimeSessions.ForgetSession(sessionID)
	}
}

func newRuntimeSessionStore(store *sessions.Store, root string) *runtimeSessionStore {
	return &runtimeSessionStore{store: store, scope: sessions.ContextScope(root), serializer: &schema.HumanReadableSerializer{}}
}

func (s *runtimeSessionStore) encode(events []*adk.SessionEvent[*schema.Message]) ([]sessions.ContextEventRecord, error) {
	records := make([]sessions.ContextEventRecord, 0, len(events))
	seen := map[string]bool{}
	for _, event := range events {
		if event == nil || event.EventID == "" {
			return nil, adk.ErrInvalidEventID
		}
		if seen[event.EventID] {
			return nil, adk.ErrDuplicateEventID
		}
		seen[event.EventID] = true
		copy := *event
		if err := adk.NormalizeSessionEventKind(&copy); err != nil {
			return nil, err
		}
		data, err := s.serializer.Marshal(&copy)
		if err != nil {
			return nil, err
		}
		records = append(records, sessions.ContextEventRecord{ID: copy.EventID, Kind: string(copy.Kind), Payload: data})
	}
	return records, nil
}
func (s *runtimeSessionStore) AppendEvents(ctx context.Context, sid string, events []*adk.SessionEvent[*schema.Message]) error {
	records, err := s.encode(events)
	if err != nil {
		return err
	}
	clean := strings.TrimPrefix(sid, "agentic:")
	if s.forgotten(clean) {
		return nil
	}
	err = s.store.AppendContextEvents(ctx, clean, s.scope, records, false)
	if errors.Is(err, sessions.ErrContextEventExists) {
		return adk.ErrDuplicateEventID
	}
	return err
}
func (s *runtimeSessionStore) LoadEvents(ctx context.Context, sid string, req *adk.LoadSessionEventsRequest) (*adk.LoadSessionEventsResult[*schema.Message], error) {
	if req == nil {
		req = &adk.LoadSessionEventsRequest{}
	}
	kinds := make([]string, len(req.Kinds))
	for i, k := range req.Kinds {
		kinds[i] = string(k)
	}
	rows, more, err := s.store.LoadContextEvents(ctx, strings.TrimPrefix(sid, "agentic:"), s.scope, req.After, req.Reverse, kinds, req.Limit)
	if errors.Is(err, sessions.ErrContextCursor) {
		return nil, adk.ErrEventIDOutOfRange
	}
	if err != nil {
		return nil, err
	}
	result := &adk.LoadSessionEventsResult[*schema.Message]{}
	for _, row := range rows {
		var event adk.SessionEvent[*schema.Message]
		if err := s.serializer.Unmarshal(row.Payload, &event); err != nil {
			return nil, err
		}
		if event.EventID != row.ID || string(event.Kind) != row.Kind {
			return nil, errors.New("runtime event header mismatch")
		}
		result.Events = append(result.Events, &event)
	}
	if more && len(result.Events) > 0 {
		result.Next = result.Events[len(result.Events)-1].EventID
	}
	return result, nil
}

func (s *runtimeSessionStore) bootstrap(ctx context.Context, sid string, history []*schema.Message) error {
	exists, err := s.store.HasContextEvents(ctx, strings.TrimPrefix(sid, "agentic:"), s.scope)
	if err != nil || exists {
		return err
	}
	if history == nil {
		history, err = migrationHistoryFrom(ctx)
		if err != nil {
			return err
		}
	}
	// Conditional insert is atomic. IDs are assigned before the first replacement,
	// so later framework edits refer to durable identities.
	imported := make([]*schema.Message, 0, len(history))
	for _, m := range history {
		if m == nil {
			continue
		}
		copy := *m
		copy.Extra = map[string]any{}
		for k, v := range m.Extra {
			copy.Extra[k] = v
		}
		adk.EnsureMessageID(&copy)
		imported = append(imported, &copy)
	}
	event := &adk.SessionEvent[*schema.Message]{EventID: uuid.NewString(), Timestamp: time.Now(), Kind: adk.SessionEventMessagesReplaced, MessagesReplaced: &imported}
	records, err := s.encode([]*adk.SessionEvent[*schema.Message]{event})
	if err != nil {
		return err
	}
	return s.store.AppendContextEvents(ctx, strings.TrimPrefix(sid, "agentic:"), s.scope, records, true)
}

// appendConversationLine records one host-authored line — a rollback notice, a
// watchdog report, a background task note — in the same log the model replays,
// so a line the UI shows is never missing from the next turn's history. It only
// writes when that log already exists: before the first run the transcript is
// imported wholesale, and an early line would make the import look unnecessary
// and drop every older turn.
//
// eventID is the transcript row's id: a retried mirror reuses it, and the store
// answers ErrContextEventExists, which is success, not a failure.
func (s *runtimeSessionStore) appendConversationLine(ctx context.Context, sid, role, content, eventID string) error {
	clean := strings.TrimPrefix(strings.TrimSpace(sid), "agentic:")
	content = strings.TrimSpace(content)
	if clean == "" || content == "" {
		return nil
	}
	exists, err := s.store.HasContextEvents(ctx, clean, s.scope)
	if err != nil || !exists {
		return err
	}
	if s.forgotten(clean) {
		return nil
	}
	var message *schema.Message
	extra := map[string]any(nil)
	switch role {
	case "assistant":
		message = schema.AssistantMessage(content, nil)
	default:
		// A runtime record is host context, not something the person said: the
		// projection renders it into the system block, and no endpoint can read
		// it as a fresh instruction.
		message = sessions.SystemNoteMessage(content)
		extra = map[string]any{sessions.ExtraAgentKind: sessions.ContextSystemNote}
	}
	if eventID == "" {
		eventID = uuid.NewString()
	}
	adk.EnsureMessageID(message)
	event := &adk.SessionEvent[*schema.Message]{
		EventID: eventID, Timestamp: time.Now(),
		Kind: adk.SessionEventMessage, Message: message, Extra: extra,
	}
	records, err := s.encode([]*adk.SessionEvent[*schema.Message]{event})
	if err != nil {
		return err
	}
	err = s.store.AppendContextEvents(ctx, clean, s.scope, records, false)
	if errors.Is(err, sessions.ErrContextEventExists) {
		return nil // already mirrored by an earlier attempt
	}
	return err
}

func (r *Runner) sessionRunnerConfig(ctx context.Context, sid string, agent adk.Agent, streaming bool, bootstrap bool) (adk.RunnerConfig, error) {
	cfg := adk.RunnerConfig{Agent: agent, CheckPointStore: r.cpStore, EnableStreaming: streaming}
	if r.runtimeSessions == nil || sid == "" {
		return cfg, nil
	}
	if !bootstrap {
		exists, err := r.runtimeSessions.store.HasContextEvents(ctx, strings.TrimPrefix(sid, "agentic:"), r.runtimeSessions.scope)
		if err != nil {
			return cfg, err
		}
		if !exists {
			return cfg, nil
		} // Legacy checkpoints retain their original history contract.
	}
	if bootstrap {
		if err := r.runtimeSessions.bootstrap(ctx, sid, nil); err != nil {
			return cfg, fmt.Errorf("initialize durable session: %w", err)
		}
	}
	cfg.SessionID, cfg.SessionStore = sid, r.runtimeSessions
	return cfg, nil
}

func (r *Runner) sessionRunMessages(ctx context.Context, sid, text string) []*schema.Message {
	if r.runtimeSessions != nil && sid != "" {
		return []*schema.Message{schema.UserMessage(text)}
	}
	return runMessages(ctx, text)
}
