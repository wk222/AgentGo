package bridge

import (
	"fmt"
	"strings"

	"agentgo/internal/pathgrant"
)

// Managing the folders the agent may use outside the workspace.
//
// These grants are now remembered on disk (pathgrant/persist.go), so the person
// has to be able to see and take back what they once approved. An approval that
// cannot be reviewed later is not a decision, it is a permanent permission.

// ListPathGrants returns the folders granted for one workspace root, with the
// workspace each belongs to. An empty root lists every workspace's grants, which
// is what the settings page needs to show the whole picture.
func (s *AppService) ListPathGrants(workspaceRoot string) map[string]any {
	root := strings.TrimSpace(workspaceRoot)
	roots := []string{root}
	if root == "" {
		roots = pathgrant.Default.Roots()
	}

	type grantRow struct {
		Workspace string `json:"workspace"`
		Path      string `json:"path"`
	}
	rows := make([]grantRow, 0)
	for _, ws := range roots {
		for _, p := range pathgrant.Default.List(ws) {
			rows = append(rows, grantRow{Workspace: ws, Path: p})
		}
	}
	return map[string]any{
		"success": true,
		"grants":  rows,
		"count":   len(rows),
		// Where they live, so "I said yes to this once" has a visible answer.
		"note": "这些是你在工作区之外批准过的文件夹，重启后依然有效。撤销后，再次使用会重新询问。",
	}
}

// RevokePathGrant takes back one grant. The path must be exactly what
// ListPathGrants returned (resolved spelling), so a caller cannot revoke "the
// whole disk" by passing a parent folder by accident.
func (s *AppService) RevokePathGrant(workspaceRoot, path string) map[string]any {
	root, target := strings.TrimSpace(workspaceRoot), strings.TrimSpace(path)
	if root == "" || target == "" {
		return map[string]any{"success": false, "error": "workspace and path are both required"}
	}
	if !pathgrant.Default.RevokeOne(root, target) {
		return map[string]any{"success": false, "error": fmt.Sprintf("no matching grant for %s", target)}
	}
	return map[string]any{"success": true, "workspace": root, "path": target}
}

// RevokeAllPathGrants drops every grant of one workspace (or all of them when
// workspaceRoot is empty), and says how many were dropped.
func (s *AppService) RevokeAllPathGrants(workspaceRoot string) map[string]any {
	root := strings.TrimSpace(workspaceRoot)
	if root != "" {
		n := len(pathgrant.Default.List(root))
		pathgrant.Default.Revoke(root)
		return map[string]any{"success": true, "revoked": n, "workspace": root}
	}
	total := 0
	for _, ws := range pathgrant.Default.Roots() {
		total += len(pathgrant.Default.List(ws))
		pathgrant.Default.Revoke(ws)
	}
	return map[string]any{"success": true, "revoked": total}
}
