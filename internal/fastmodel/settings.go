// Package fastmodel is a cheap, low-latency model channel for the small tasks
// that should not wait on the chat model: titles, routing, summaries, tool
// argument repair. It streams, enforces a first-token and a total budget, and
// records its own metrics. It knows nothing about the agent or the UI: callers
// pass the chat model in as a fallback and get text back.
package fastmodel

import (
	"strings"
	"time"

	"agentgo/internal/config"
)

// MainModel is the chat model a call falls back to when no fast model of its
// own is configured.
type MainModel struct {
	APIBase string
	APIKey  string
	Model   string
}

// Settings is one resolved fast-model channel.
type Settings struct {
	APIBase          string
	APIKey           string
	Model            string
	Stream           bool
	MaxTokens        int
	Temperature      float64
	FirstTokenBudget time.Duration
	Timeout          time.Duration
	// Dedicated reports whether a fast model or endpoint of its own is
	// configured; without one the chat model answers, which is slower.
	Dedicated bool
}

// Resolve reads the fast-model flags on top of the chat model. An empty model,
// base or key falls back to the chat model's, so the channel works out of the
// box and gets cheaper as soon as a fast model is configured.
func Resolve(main MainModel) Settings {
	ownBase := strings.TrimSpace(config.FastAPIBase.Get())
	ownModel := strings.TrimSpace(config.FastModel.Get())

	s := Settings{
		APIBase:     ownBase,
		APIKey:      config.FastAPIKey.Get(),
		Model:       ownModel,
		Stream:      config.FastStream.On(),
		MaxTokens:   config.FastMaxTokens.Get(),
		Temperature: config.FastTemperature.Get(),
		Dedicated:   ownBase != "" || ownModel != "",
	}
	if s.APIBase == "" {
		s.APIBase = strings.TrimSpace(main.APIBase)
	}
	if s.APIKey == "" {
		s.APIKey = main.APIKey
	}
	if s.Model == "" {
		s.Model = strings.TrimSpace(main.Model)
	}

	s.FirstTokenBudget = msDuration(config.FastFirstTokenMS.Get(), 2*time.Second)
	s.Timeout = msDuration(config.FastTimeoutMS.Get(), 15*time.Second)
	if s.Timeout < s.FirstTokenBudget {
		s.Timeout = s.FirstTokenBudget
	}
	return s
}

// Available reports whether a call can be made with these settings.
func (s Settings) Available() bool {
	return strings.TrimSpace(s.APIBase) != "" &&
		strings.TrimSpace(s.APIKey) != "" &&
		strings.TrimSpace(s.Model) != ""
}

// msDuration turns a millisecond flag into a duration; 0 or less keeps def.
func msDuration(ms int, def time.Duration) time.Duration {
	if ms <= 0 {
		return def
	}
	return time.Duration(ms) * time.Millisecond
}
