package channels

import (
	"strings"
	"testing"
)

func TestMaskURLHidesCredentialSegmentsAndQueryValues(t *testing.T) {
	cases := []struct{ in, leak string }{
		{"https://open.feishu.cn/open-apis/bot/v2/hook/0123456789abcdef0123456789abcdef", "0123456789abcdef0123456789abcdef"},
		{"https://oapi.dingtalk.com/robot/send?access_token=tok_secret_value_1234&timestamp=1", "tok_secret_value_1234"},
		{"https://api.telegram.org/bot123456789:AAHsecretsecretsecret/sendMessage", "AAHsecretsecretsecret"},
	}
	for _, c := range cases {
		got := MaskURL(c.in)
		if strings.Contains(got, c.leak) {
			t.Errorf("MaskURL(%q) leaked credential: %s", c.in, got)
		}
	}
	if got := MaskURL("https://api.telegram.org/bot123456789:AAHsecretsecretsecret/sendMessage"); !strings.HasSuffix(got, "/sendMessage") {
		t.Errorf("short method segment must stay readable: %s", got)
	}
}

func TestRedactedSpecAndSendResultKeepStructure(t *testing.T) {
	spec := ChannelSpec{
		Name: "ops", Kind: KindFeishu, Enabled: true,
		WebhookURL: "https://open.feishu.cn/open-apis/bot/v2/hook/0123456789abcdef0123456789abcdef",
		Secret:     "super_secret_value", BotToken: "123456:ABCDEFGHIJ",
		Headers: map[string]string{"Authorization": "Bearer abcdefghijklmnop"},
	}
	r := spec.Redacted()
	if r.Name != "ops" || r.Kind != KindFeishu || !r.Enabled {
		t.Fatalf("non-secret fields must survive: %+v", r)
	}
	for _, leak := range []string{"super_secret_value", "ABCDEFGHIJ", "0123456789abcdef0123456789abcdef", "abcdefghijklmnop"} {
		if strings.Contains(r.Secret+r.BotToken+r.WebhookURL+r.Headers["Authorization"], leak) {
			t.Errorf("Redacted leaked %q: %+v", leak, r)
		}
	}
	if spec.Secret != "super_secret_value" {
		t.Fatal("Redacted must not mutate the receiver")
	}

	res := &SendResult{Envelope: &OutboundEnvelope{
		URL:     spec.WebhookURL,
		Headers: map[string]string{"Content-Type": "application/json", "X-AgentGo-Signature": "sha256=abc", "Authorization": "Bearer abcdefghijklmnop"},
	}}
	out := res.Redacted()
	if out.Envelope.Headers["Content-Type"] != "application/json" || out.Envelope.Headers["X-AgentGo-Signature"] != "sha256=abc" {
		t.Errorf("readable headers were masked: %+v", out.Envelope.Headers)
	}
	if strings.Contains(out.Envelope.Headers["Authorization"], "abcdefghijklmnop") || strings.Contains(out.Envelope.URL, "0123456789abcdef0123456789abcdef") {
		t.Errorf("envelope leaked: %+v", out.Envelope)
	}
	if res.Envelope.URL != spec.WebhookURL {
		t.Fatal("Redacted must not mutate the original envelope")
	}
}
