package bridge

import (
	"log"

	"agentgo/internal/tools"
)

// memberToolDTO is one tool a team member made for itself, as the tool list shows it.
type memberToolDTO struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	CreatedBy   string   `json:"created_by"`
	CreatedAt   int64    `json:"created_at"`
	EnvVars     []string `json:"env_vars"`
}

// ListMemberTools returns the tools team members made, newest first.
func (s *AppService) ListMemberTools() map[string]any {
	list, err := tools.ListMemberTools(s.rt.dynStore)
	if err != nil {
		return map[string]any{"success": false, "error": err.Error()}
	}
	out := make([]memberToolDTO, 0, len(list))
	for _, d := range list {
		env := d.EnvVars
		if env == nil {
			env = []string{}
		}
		out = append(out, memberToolDTO{Name: d.Name, Description: d.Description, CreatedBy: d.CreatedBy, CreatedAt: d.CreatedAt, EnvVars: env})
	}
	return map[string]any{"success": true, "tools": out}
}

// DeleteUserCreatedTool deletes a tool a member made for itself: it leaves the registry (so no run can call it
// any more), the store and the capability list. A tool nobody marked as a member's, built-ins included, is refused.
func (s *AppService) DeleteUserCreatedTool(name string) map[string]any {
	if err := tools.DeleteMemberTool(s.rt.dynStore, s.rt.toolReg, name); err != nil {
		return map[string]any{"success": false, "error": err.Error()}
	}
	if s.rt.capBus != nil {
		if err := s.rt.capBus.Delete("tool:" + name + ":agent"); err != nil {
			log.Printf("[tools] drop capability of deleted tool %s: %v", name, err)
		}
	}
	return map[string]any{"success": true, "name": name}
}
