package tools

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"agentgo/internal/channels"
	"agentgo/internal/evidence"

	"github.com/cloudwego/eino/components/tool/utils"
)

type channelManagerInput struct {
	Action     string            `json:"action" jsonschema:"required,description=Action: 'list' (list configured channel adapters)\\, 'upsert' (add or update a channel adapter: feishu/dingtalk/wecom/telegram/webhook)\\, 'remove' (delete a channel adapter)\\, 'send' (send or dry-run a message through a channel)\\, or 'parse_inbound' (test inbound webhook payload normalization)"`
	Name       string            `json:"name,omitempty" jsonschema:"description=Channel adapter identifier (e.g. 'ops_feishu'\\, 'sec_dingtalk')"`
	Kind       string            `json:"kind,omitempty" jsonschema:"description=Adapter protocol for action=upsert: 'webhook'\\, 'feishu'\\, 'dingtalk'\\, 'wecom'\\, or 'telegram'"`
	Label      string            `json:"label,omitempty" jsonschema:"description=Human-friendly display label"`
	WebhookURL string            `json:"webhook_url,omitempty" jsonschema:"description=Target webhook URL for feishu/dingtalk/wecom/webhook"`
	Secret     string            `json:"secret,omitempty" jsonschema:"description=Optional HMAC signing secret (Feishu v2 sign\\, DingTalk sign\\, or X-AgentGo-Signature)"`
	BotToken   string            `json:"bot_token,omitempty" jsonschema:"description=Telegram bot token for kind=telegram"`
	ChatID     string            `json:"chat_id,omitempty" jsonschema:"description=Telegram chat_id for kind=telegram"`
	Headers    map[string]string `json:"headers,omitempty" jsonschema:"description=Extra HTTP headers for outbound webhook calls"`
	Note       string            `json:"note,omitempty" jsonschema:"description=Usage notes for this channel"`
	Title      string            `json:"title,omitempty" jsonschema:"description=Message title for action=send"`
	Text       string            `json:"text,omitempty" jsonschema:"description=Message body for action=send, or raw inbound JSON for action=parse_inbound"`
	TextRef    string            `json:"text_ref,omitempty" jsonschema:"description=For action=send: a content_vault receipt (cref:...) instead of text — the pinned original is sent byte-identical, immune to re-transcription drift"`
	DryRun     bool              `json:"dry_run,omitempty" jsonschema:"description=For action=send: build and sign the envelope without sending over the network"`
	AllowStale bool              `json:"allow_stale,omitempty" jsonschema:"description=For action=send: permit numbers sourced only from stale tool data — requires the deployment opt-in and every such number must carry an as-of; the program prepends the cutoff honesty label itself"`
}

type channelManagerOutput struct {
	Success  bool                     `json:"success"`
	Action   string                   `json:"action"`
	Channel  *channels.ChannelSpec    `json:"channel,omitempty"`
	Channels []channels.ChannelSpec   `json:"channels,omitempty"`
	Send     *channels.SendResult     `json:"send,omitempty"`
	Inbound  *channels.InboundMessage `json:"inbound,omitempty"`
	Message  string                   `json:"message,omitempty"`
}

// migrateLegacyChannels 把旧位置的配置搬到数据目录一次；两边都在时以数据目录为准，旧文件留在原地不动。
func migrateLegacyChannels(legacy, target string) {
	if legacy == "" || target == "" || legacy == target {
		return
	}
	if _, err := os.Stat(target); err == nil {
		return // 新位置已有配置，不覆盖
	}
	raw, err := os.ReadFile(legacy)
	if err != nil {
		return // 没有旧配置，没什么可搬
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return
	}
	_ = os.WriteFile(target, raw, 0o600) // 里面有 webhook secret，权限收紧
}

// RegisterChannelManagerTool registers `manage_channel` so the agent can add,
// configure, test and dispatch to external IM/webhook channels (Feishu, DingTalk,
// WeCom, Telegram, generic Webhooks).
func RegisterChannelManagerTool(r *Registry, workspaceRoot, dataDir string) error {
	// 渠道是全应用基础设施：IM 会话按名字引用渠道，跟「当前打开哪个项目」无关。
	// 配置存数据目录；早期版本存在工作区 .agentgo/channels.json 的，首次启动搬过来。
	cfgPath := ""
	if strings.TrimSpace(dataDir) != "" {
		cfgPath = filepath.Join(dataDir, "channels.json")
		if legacy := filepath.Join(workspaceRoot, ".agentgo", "channels.json"); strings.TrimSpace(workspaceRoot) != "" {
			migrateLegacyChannels(legacy, cfgPath)
		}
	} else if strings.TrimSpace(workspaceRoot) != "" {
		cfgPath = filepath.Join(workspaceRoot, ".agentgo", "channels.json")
	}
	hub := channels.NewHub(cfgPath)

	t, err := utils.InferTool("manage_channel",
		"Modular channel adapter manager: register/update/remove external notification & webhook channels (feishu, dingtalk, wecom, telegram, webhook with HMAC signing), send messages (or dry_run to inspect signed payloads), and normalize inbound webhook events.",
		func(ctx context.Context, in channelManagerInput) (channelManagerOutput, error) {
			_ = hub.Load()
			action := strings.ToLower(strings.TrimSpace(in.Action))
			switch action {
			case "list":
				specs := hub.List()
				for i := range specs {
					specs[i] = specs[i].Redacted()
				}
				return channelManagerOutput{Success: true, Action: "list", Channels: specs}, nil

			case "upsert":
				spec, err := hub.Upsert(channels.ChannelSpec{
					Name:       in.Name,
					Kind:       in.Kind,
					Label:      in.Label,
					Enabled:    true,
					WebhookURL: in.WebhookURL,
					Secret:     in.Secret,
					BotToken:   in.BotToken,
					ChatID:     in.ChatID,
					Headers:    in.Headers,
					Note:       in.Note,
				})
				if err != nil {
					return channelManagerOutput{Success: false, Action: "upsert", Message: err.Error()}, nil
				}
				shown := spec.Redacted()
				return channelManagerOutput{
					Success: true,
					Action:  "upsert",
					Channel: &shown,
					Message: "channel adapter saved and enabled",
				}, nil

			case "remove":
				ok, err := hub.Remove(in.Name)
				if err != nil {
					return channelManagerOutput{Success: false, Action: "remove", Message: err.Error()}, nil
				}
				msg := "channel removed"
				if !ok {
					msg = "channel not found"
				}
				return channelManagerOutput{Success: ok, Action: "remove", Message: msg}, nil

			case "send":
				text := in.Text
				if ref := strings.TrimSpace(in.TextRef); ref != "" {
					v, verr := vaultFor(dataDir)
					if verr != nil {
						return channelManagerOutput{Success: false, Action: "send", Message: verr.Error()}, nil
					}
					resolved, rerr := v.Resolve(ctx, ref)
					if rerr != nil {
						return channelManagerOutput{Success: false, Action: "send", Message: rerr.Error()}, nil
					}
					text = resolved
				}
				// 数字不经过模型的手： outbound 文本里有分量的数字必须能回溯到
				// 最近的工具返回或用户原话。用户明确提供的数字（在会话里说过）天然
				// 通过；模型估算、心算、编造的在任何返回里都找不到出处，发不出去。
				degraded := false
				if os.Getenv("AGENTGO_NUMPOOL_SEND") != "off" {
					if in.AllowStale {
						// 降级发送是双重闸门：部署要开（AGENTGO_ALLOW_STALE_SEND=on），
						// 调用也要点名（allow_stale=true）——数据过期时「不发」永远是默认。
						if os.Getenv("AGENTGO_ALLOW_STALE_SEND") != "on" {
							return channelManagerOutput{Success: false, Action: "send", Message: "没有开启过期降级发送（AGENTGO_ALLOW_STALE_SEND=on），不能带 allow_stale；数据过期时不要发"}, nil
						}
						asOfs, cerr := evidence.SharedNumPool().CheckAllowStale(text)
						if cerr != nil {
							return channelManagerOutput{Success: false, Action: "send", Message: cerr.Error()}, nil
						}
						if len(asOfs) > 0 {
							// 诚实前缀由程序加，不靠模型自觉：读者必须一眼看出这批
							// 数字不是最新的，以及数据截至什么时候。
							degraded = true
							text = "【数据非最新】数据截至 " + strings.Join(asOfs, "、") + "，上游刷新延迟\n" + text
						}
					} else if cerr := evidence.SharedNumPool().Check(text); cerr != nil {
						return channelManagerOutput{Success: false, Action: "send", Message: cerr.Error()}, nil
					}
				}
				res, err := hub.Send(ctx, in.Name, in.Title, text, in.DryRun)
				if err != nil {
					return channelManagerOutput{Success: false, Action: "send", Message: err.Error()}, nil
				}
				// 真发成功由工具落账，不靠模型自觉：「我发出去了」是最容易出现
				// 漂移的那类声称，团队小本本只认工具写的事实。dry_run 不算发。
				if !in.DryRun && res.StatusCode >= 200 && res.StatusCode < 300 {
					if l, lerr := LedgerFor(dataDir); lerr == nil {
						summary := in.Title
						if summary == "" {
							if rs := []rune(text); len(rs) > 80 {
								summary = string(rs[:80])
							} else {
								summary = text
							}
						}
						entryKind := "channel_send"
						if degraded {
							// 降级发送是事实但必须要能区分：过期数字不能当作
							// 「上次通报的数字」被后来引用。
							entryKind = "channel_send_stale"
						}
						_ = l.CommitEntry(ctx, ledgerScope(ctx), entryKind, in.Name, strings.TrimSpace(in.TextRef), summary)
					}
				}
				return channelManagerOutput{
					Success: true,
					Action:  "send",
					Send:    res.Redacted(),
				}, nil

			case "parse_inbound":
				msg, err := hub.ParseInbound(in.Name, []byte(in.Text))
				if err != nil {
					return channelManagerOutput{Success: false, Action: "parse_inbound", Message: err.Error()}, nil
				}
				return channelManagerOutput{
					Success: true,
					Action:  "parse_inbound",
					Inbound: msg,
				}, nil

			default:
				return channelManagerOutput{
					Success: false,
					Action:  in.Action,
					Message: "unknown action (want list|upsert|remove|send|parse_inbound)",
				}, nil
			}
		})
	if err != nil {
		return err
	}
	r.AddTool(t)
	return nil
}
