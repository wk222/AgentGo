package bridge

import (
	"context"
	"time"

	"agentgo/internal/extension"
)

// ListExtensions returns every registered extension's manifest plus whether
// it is running. It is part of the generic extension surface: the kernel
// exposes this one listing instead of a per-extension status method.
func (s *AppService) ListExtensions() []map[string]any {
	out := []map[string]any{}
	for _, ext := range extension.All() {
		man := ext.Manifest()
		_, running := runningExtensions.Load(man.ID)
		out = append(out, map[string]any{
			"id":          man.ID,
			"label":       man.Label,
			"summary":     man.Summary,
			"version":     man.Version,
			"contributes": man.Contributes,
			"permissions": man.Permissions,
			"running":     running,
		})
	}
	return out
}

// ExtensionCall is the single desktop IPC entry point for every extension.
// Results never contain secrets (extensions guarantee this); a result
// carrying "open_url" asks the host to open it in the system browser, which
// is how SSO-style login flows stay extension-private.
func (s *AppService) ExtensionCall(ctx context.Context, extensionID, action, payload string) map[string]any {
	value, ok := runningExtensions.Load(extensionID)
	if !ok {
		return map[string]any{"ok": false, "error": "当前构建未启用该扩展"}
	}
	ext := value.(extension.Extension)
	ctx, cancel := context.WithTimeout(ctx, 110*time.Second)
	defer cancel()
	result := ext.Call(ctx, action, payload)
	if url, isStr := result["open_url"].(string); isStr && url != "" {
		delete(result, "open_url")
		if err := s.openExternalURL(url); err != nil {
			result["browser_error"] = "无法打开系统浏览器，请复制登录链接后打开"
		}
	}
	return result
}
