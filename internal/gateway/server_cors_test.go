package gateway

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func corsProbe(token, origin string) (code int, allowOrigin string) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	rec := httptest.NewRecorder()
	corsMiddleware(token, ok).ServeHTTP(rec, req)
	return rec.Code, rec.Header().Get("Access-Control-Allow-Origin")
}

func TestCorsReflectsLoopbackOrigins(t *testing.T) {
	for _, origin := range []string{"http://localhost:3000", "http://127.0.0.1:8080", "http://[::1]:9000"} {
		if _, got := corsProbe("", origin); got != origin {
			t.Errorf("loopback origin %s 应被反射，得到 %q", origin, got)
		}
	}
}

func TestCorsDoesNotEchoAnyOriginWithoutToken(t *testing.T) {
	// 无 token 的 loopback 开发模式：任何网站都不能借浏览器读写本地网关
	if _, got := corsProbe("", "https://evil.example.com"); got != "" {
		t.Fatalf("无 token 时外部 origin 不应被反射，得到 %q", got)
	}
}

func TestCorsReflectsForeignOriginWhenTokenGuards(t *testing.T) {
	// 有 token 时浏览器页面没有 token 也读不到东西，反射无妨（集成用的 hosted web UI）
	if _, got := corsProbe("secret", "https://integrator.example.com"); got != "https://integrator.example.com" {
		t.Fatal("有 token 时外部 origin 应被反射")
	}
}

func TestCorsNoOriginHeaderMeansNonBrowser(t *testing.T) {
	// 非浏览器客户端不带 Origin，本来就不需要 CORS 头
	if _, got := corsProbe("", ""); got != "" {
		t.Fatalf("无 Origin 不应回 CORS 头，得到 %q", got)
	}
}

func TestLoopbackBindClassification(t *testing.T) {
	loopback := []string{"127.0.0.1:8080", "localhost:80", ":9090", "[::1]:8080"}
	for _, a := range loopback {
		if !loopbackBind(a) {
			t.Errorf("%s 应判为回环", a)
		}
	}
	for _, a := range []string{"0.0.0.0:8080", "192.168.1.5:80", "example.com:80"} {
		if loopbackBind(a) {
			t.Errorf("%s 不是回环", a)
		}
	}
}

func TestStartRefusesNetworkBindWithoutToken(t *testing.T) {
	s := NewServer(Config{Addr: "0.0.0.0:18099"}, nil)
	err := s.Start()
	if err == nil || !strings.Contains(err.Error(), "AGENTGO_GATEWAY_TOKEN") {
		t.Fatalf("无 token 绑非回环必须拒绝并指引：%v", err)
	}
}
