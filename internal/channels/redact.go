package channels

import (
	"net/url"
	"strings"
)

// credentialSegmentLen is the shortest URL path segment treated as a credential (webhook ids, bot tokens).
const credentialSegmentLen = 16

// maskSecret keeps only the edges of a credential so it stays recognisable without being usable.
func maskSecret(s string) string {
	if s == "" {
		return ""
	}
	if len(s) <= 8 {
		return "***"
	}
	return s[:3] + "***" + s[len(s)-3:]
}

// MaskURL hides the credential-bearing parts of a webhook URL: long path segments and all query values.
func MaskURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return maskSecret(raw)
	}
	segs := strings.Split(u.Path, "/")
	for i, s := range segs {
		if len(s) >= credentialSegmentLen {
			segs[i] = maskSecret(s)
		}
	}
	u.Path = strings.Join(segs, "/")
	u.RawPath = ""
	q := u.Query()
	for k, vs := range q {
		for i, v := range vs {
			vs[i] = maskSecret(v)
		}
		q[k] = vs
	}
	u.RawQuery = strings.ReplaceAll(q.Encode(), "%2A", "*")
	return u.String()
}

// Redacted returns a copy that is safe to show to a model or a log: secrets, tokens, webhook credentials and custom header values are masked.
func (s ChannelSpec) Redacted() ChannelSpec {
	s.Secret = maskSecret(s.Secret)
	s.BotToken = maskSecret(s.BotToken)
	if s.WebhookURL != "" {
		s.WebhookURL = MaskURL(s.WebhookURL)
	}
	if len(s.Headers) > 0 {
		masked := make(map[string]string, len(s.Headers))
		for k, v := range s.Headers {
			masked[k] = maskSecret(v)
		}
		s.Headers = masked
	}
	return s
}

// Redacted returns a copy of the result whose envelope hides URL credentials and custom header values.
// The Content-Type and the HMAC signature header stay readable: the latter is derived from the secret, not the secret itself.
func (r *SendResult) Redacted() *SendResult {
	if r == nil || r.Envelope == nil {
		return r
	}
	out := *r
	env := *r.Envelope
	env.URL = MaskURL(env.URL)
	env.Headers = make(map[string]string, len(r.Envelope.Headers))
	for k, v := range r.Envelope.Headers {
		if strings.EqualFold(k, "Content-Type") || strings.EqualFold(k, "X-AgentGo-Signature") {
			env.Headers[k] = v
		} else {
			env.Headers[k] = maskSecret(v)
		}
	}
	out.Envelope = &env
	return &out
}
