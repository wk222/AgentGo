package workflow

import "time"

// NodeEventType is the event a node emits while it is still running.
const NodeEventType = "node_event"

// EmitNodeEvent lets a node report progress while it runs — a loop walking its
// items, a parallel fan-out, a plugin node streaming its own steps. It is the
// node-level counterpart of the start/done/error events the engine emits around
// a node, and it is what tRPC-Agent-Go's Graph hands every node as an
// EventEmitter.
//
// kind is a short machine label ("item", "branch", "progress"); text is what a
// person reads. Nothing is persisted and nothing fails the run: the host
// forwards these to the UI and ignores them otherwise, so a node may emit as
// often as it likes. NodeType stays empty on purpose — the host keys
// notifications on it.
func (rc RunContext) EmitNodeEvent(nodeID, kind, text string) {
	if rc.OnEvent == nil || nodeID == "" {
		return
	}
	rc.OnEvent(Event{
		RunID:     rc.RunID,
		NodeID:    nodeID,
		Type:      NodeEventType,
		Input:     kind,
		Output:    text,
		Timestamp: time.Now().Unix(),
	})
}
