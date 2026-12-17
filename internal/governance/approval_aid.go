package governance

import (
	"context"
	"sync"
)

// ApprovalAid is what a tool that spends money or sends data away adds to its own approval. The arguments of a call
// say what was asked for; they do not say who will be paid, which model will answer or how large the result will be,
// and a person deciding needs exactly that. The aid is declared by the plugin that owns the tool, so the policy needs no
// tool names.
type ApprovalAid struct {
	// Note is shown with the approval request, under the arguments. Empty: nothing is added.
	Note func(argumentsJSON string) string
	// Waive says this call needs no question because it can cost nothing and send nothing (a result that is already
	// on disk). The reason goes to the audit trail. It is asked only after the policy has decided to ask.
	Waive func(ctx context.Context, argumentsJSON string) (waive bool, reason string)
}

var (
	approvalAidMu sync.RWMutex
	approvalAids  = map[string]ApprovalAid{}
	approvalAidID int64
	approvalAidAt = map[string]int64{}
)

// RegisterApprovalAid declares the aid of a tool and returns the function that withdraws it. A later registration of the
// same name wins, and the earlier one's dispose then leaves it alone.
func RegisterApprovalAid(name string, a ApprovalAid) (dispose func()) {
	approvalAidMu.Lock()
	defer approvalAidMu.Unlock()
	approvalAidID++
	id := approvalAidID
	approvalAids[name], approvalAidAt[name] = a, id
	return func() {
		approvalAidMu.Lock()
		defer approvalAidMu.Unlock()
		if approvalAidAt[name] == id {
			delete(approvalAids, name)
			delete(approvalAidAt, name)
		}
	}
}

func approvalAidOf(name string) (ApprovalAid, bool) {
	approvalAidMu.RLock()
	defer approvalAidMu.RUnlock()
	a, ok := approvalAids[name]
	return a, ok
}
