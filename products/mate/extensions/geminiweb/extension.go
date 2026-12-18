// Package geminiweb adapts the official Gemini website to AgentGo's local model
// connection. Google credentials stay inside a dedicated Chrome/Edge profile.
package geminiweb

import (
	"context"

	"agentgo/internal/extension"
)

type Extension struct{ svc *Service }

func (e *Extension) Manifest() extension.Manifest {
	return extension.Manifest{
		ID: "geminiweb", Label: "Gemini 网页（实验性）", Version: "2",
		Summary:     "使用独立浏览器中的 Google 登录和 Gemini 网页模型；默认不连接、不改动当前模型。",
		Contributes: []string{"settings-card", "model-provider"},
		Permissions: []string{"network", "bind-llm", "open-external"},
		Config: []extension.ConfigField{
			{Key: "browser_path", Type: "string", Label: "Chrome / Edge 可执行文件（留空自动查找）"},
			{Key: "timeout_seconds", Type: "string", Default: "180", Label: "网页完整回答超时"},
			{Key: "max_prompt_bytes", Type: "string", Default: "262144", Label: "单次发送最大 UTF-8 字节数"},
			{Key: "max_concurrent", Type: "string", Default: "2", Label: "同时进行的网页请求数（1-8，过大会增加账号风控风险）"},
		},
	}
}

func (e *Extension) Start(ctx context.Context, host extension.Host) error {
	s, err := newService(host)
	if err != nil {
		return err
	}
	e.svc = s
	host.RegisterModelLimits(s.modelLimits)
	return nil
}

func (e *Extension) Call(ctx context.Context, action, payload string) map[string]any {
	if e.svc == nil {
		return map[string]any{"ok": false, "error": "Gemini Web 扩展尚未启动"}
	}
	return e.svc.call(ctx, action, payload)
}

func (e *Extension) Stop() {
	if e.svc != nil {
		e.svc.close()
	}
}

var _ extension.Extension = (*Extension)(nil)
