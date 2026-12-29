package bridge

import (
	"context"
	"strings"
	"time"
)

// 输入框的「增强提示词」：把口语草稿改写成清晰可执行的任务指示。用快速模型通道，
// 是一个会话语义之外的小请求——不进记忆、不进审计，就像拼写检查。

type EnhancePromptReply struct {
	Success bool   `json:"success"`
	Text    string `json:"text,omitempty"`
	Error   string `json:"error,omitempty"`
}

// 改写契约的要点：保原意、不加戏、不缩水、输出即成品。最后一条最容易破——模型
// 很想解释自己改了什么，但这段文字会直接落进输入框，任何前后缀都是污染。
const enhanceSystem = `你是提示词改写助手。用户发来一段草稿，你把它改写成一条清晰、具体、可执行的任务指示，交给另一个 AI 智能体执行。

规则：
- 保持原意。绝不增加用户没提的要求，也不删掉任何具体要求
- 口语化表达改成清晰的书面指示；指代不明处保留原样而不是猜测
- 规模相当：一句话的草稿改写完还是一两句话，不要扩成作文
- 用与用户相同的语言
- 不要回答草稿里的问题，你的任务是改写，不是执行
- 如果原文已经足够清晰，只做最小润色
- 只输出改写后的指示本身：不解释、不加引号、不加任何前后缀`

// EnhancePrompt 把输入框草稿改写得更清楚。原文不动，成败都在返回值里，由界面决定替换。
func (s *AppService) EnhancePrompt(text string) EnhancePromptReply {
	text = strings.TrimSpace(text)
	if text == "" {
		return EnhancePromptReply{Error: "输入框是空的，先写点草稿"}
	}
	if !s.rt.fastModel().Available() {
		return EnhancePromptReply{Error: "模型还没配置好，先去设置里检查模型连接"}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	out, err := s.rt.fastTask(ctx, "enhance_prompt", enhanceSystem, text)
	if err != nil {
		return EnhancePromptReply{Error: "改写失败：" + err.Error()}
	}
	out = strings.TrimSpace(out)
	if out == "" {
		return EnhancePromptReply{Error: "模型没有给出改写结果，再试一次"}
	}
	return EnhancePromptReply{Success: true, Text: out}
}
