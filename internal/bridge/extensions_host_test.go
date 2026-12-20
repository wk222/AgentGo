package bridge

import (
	"context"
	"database/sql"
	"slices"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"agentgo/internal/agent"
	"agentgo/internal/extension"
	"agentgo/internal/taskhub"
)

type fakeExtension struct{ id string }

func (f *fakeExtension) Manifest() extension.Manifest {
	return extension.Manifest{ID: f.id, Label: "Fake", Contributes: []string{"settings-card"}}
}
func (f *fakeExtension) Start(context.Context, extension.Host) error { return nil }
func (f *fakeExtension) Call(_ context.Context, action, payload string) map[string]any {
	return map[string]any{"ok": true, "action": action, "payload": payload}
}
func (f *fakeExtension) Stop() {}

func TestExtensionCallRoutesByID(t *testing.T) {
	ext := &fakeExtension{id: "fake-ext-for-test"}
	runningExtensions.Store(ext.id, ext)
	t.Cleanup(func() { runningExtensions.Delete(ext.id) })

	s := &AppService{}
	res := s.ExtensionCall(context.Background(), "fake-ext-for-test", "status", "{}")
	if res["ok"] != true || res["action"] != "status" {
		t.Fatalf("ExtensionCall should route to the running extension: %v", res)
	}
	res = s.ExtensionCall(context.Background(), "not-installed", "status", "{}")
	if res["ok"] != false {
		t.Fatalf("unknown extension must answer not-enabled: %v", res)
	}
}

// ReadLLM exposes the API key, so it must answer only for extensions that declare "read-llm",
// and only when a usable model is configured.
func TestExtensionHostReadLLMIsPermissionGated(t *testing.T) {
	rt := &Runtime{llm: LLMConfig{APIBase: "https://llm.example/v1", APIKey: "sk-test", Model: "m1"}}

	denied := &extensionHost{rt: rt}
	if _, _, _, ok := denied.ReadLLM(); ok {
		t.Fatal("没有声明 read-llm 权限的扩展不能拿到模型密钥")
	}
	allowed := &extensionHost{rt: rt, readLLM: true}
	base, key, model, ok := allowed.ReadLLM()
	if !ok || base != "https://llm.example/v1" || key != "sk-test" || model != "m1" {
		t.Fatalf("声明了权限应拿到当前模型: %q %q %q %v", base, key, model, ok)
	}
	empty := &extensionHost{rt: &Runtime{llm: LLMConfig{APIBase: "https://llm.example/v1"}}, readLLM: true}
	if _, _, _, ok := empty.ReadLLM(); ok {
		t.Fatal("没配模型名时不能当作可用")
	}
	if _, _, _, ok := (&extensionHost{readLLM: true}).ReadLLM(); ok {
		t.Fatal("没有 runtime 不能 panic，也不能返回可用")
	}
}

func TestExtensionPluginSkipsDisabledAndNilRuntime(t *testing.T) {
	ext := &fakeExtension{id: "fake-ext-for-test"}
	if _, ok := extensionPlugin(nil, ext); ok {
		t.Fatal("nil runtime must skip extension assembly")
	}
	t.Setenv("AGENTGO_EXT_FAKE_EXT_FOR_TEST", "off")
	rt := &Runtime{}
	if _, ok := extensionPlugin(rt, ext); ok {
		t.Fatal("AGENTGO_EXT_<ID>=off must skip the extension")
	}
}

// StartConversation starts work of its own, so it answers only for extensions that declare "start-conversation";
// the run is new (bound to no session) and reported active until it finishes.
func TestExtensionHostStartConversationIsPermissionGated(t *testing.T) {
	conn, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	conn.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = conn.Close() })
	hub, err := taskhub.New(conn)
	if err != nil {
		t.Fatal(err)
	}
	release := make(chan struct{})
	var gotSession, gotInput string
	started := make(chan struct{}, 1)
	hub.SetRunner(func(_ context.Context, tk taskhub.Task, _ func(taskhub.Event)) error {
		gotSession, gotInput = tk.SessionID, tk.Input
		started <- struct{}{}
		<-release
		return nil
	})
	rt := &Runtime{taskHub: hub}

	if _, err := (&extensionHost{rt: rt, id: "x"}).StartConversation("hi"); err == nil {
		t.Fatal("没有声明 start-conversation 权限的扩展不能开对话")
	}
	allowed := &extensionHost{rt: rt, id: "x", startConv: true}
	if _, err := allowed.StartConversation("  "); err == nil {
		t.Fatal("空提示词不能开对话")
	}
	if _, err := (&extensionHost{id: "x", startConv: true}).StartConversation("hi"); err == nil {
		t.Fatal("没有任务中心不能 panic，也不能算成功")
	}
	id, err := allowed.StartConversation("处理群消息")
	if err != nil || id == "" {
		t.Fatalf("声明了权限应该能开：%q %v", id, err)
	}
	<-started
	if gotSession != "" || gotInput != "处理群消息" {
		t.Fatalf("应是不绑定会话、带原提示词的新对话：session=%q input=%q", gotSession, gotInput)
	}
	if st := allowed.ConversationStatus(id); st != taskhub.StatusRunning && st != taskhub.StatusQueued {
		t.Fatalf("还在跑时应报告在跑：%q", st)
	}
	if st := (&extensionHost{rt: rt, id: "x"}).ConversationStatus(id); st != "" {
		t.Fatalf("没有权限的扩展查不到任务状态：%q", st)
	}
	close(release)
	deadline := time.Now().Add(3 * time.Second)
	for allowed.ConversationStatus(id) != taskhub.StatusCompleted {
		if time.Now().After(deadline) {
			t.Fatalf("跑完后应报告 completed：%q", allowed.ConversationStatus(id))
		}
		time.Sleep(5 * time.Millisecond)
	}
}
// A conversation started for an extension reads text an outside party wrote, so it must never be handed a shell,
// a script runner or a way to publish code. The host starts it restricted; the list it passes must hide those tools
// from the model on the real first turn of every profile, while the ordinary tools stay.
func TestExtensionConversationRunsWithoutShellAndPublishTools(t *testing.T) {
	conn, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	conn.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = conn.Close() })
	hub, err := taskhub.New(conn)
	if err != nil {
		t.Fatal(err)
	}
	denied := make(chan []string, 1)
	hub.SetRunner(func(_ context.Context, tk taskhub.Task, _ func(taskhub.Event)) error {
		denied <- tk.DenyTools
		return nil
	})
	host := &extensionHost{rt: &Runtime{taskHub: hub}, id: "x", startConv: true}
	if _, err := host.StartConversation("处理群消息"); err != nil {
		t.Fatal(err)
	}
	got := <-denied
	for _, name := range []string{"execute_bash", "shell_start", "run_elevated", "execute_code", "git_push", "github_create_pr"} {
		if !slices.Contains(got, name) {
			t.Errorf("%s is not denied to an extension's conversation: %v", name, got)
		}
	}

	rt := bootWithFirstPartyPlugins(t)
	for _, p := range []agent.ModeProfile{agent.ModeAssistant, agent.ModeAppMatrix, agent.ModeReverse, agent.ModeAdmin} {
		plain := agent.SessionMode{Profile: p, Canvas: agent.CanvasBalanced}
		if !slices.Contains(agent.FirstTurnToolNames(rt.toolReg, plain), "execute_bash") {
			t.Fatalf("%s: without a denial execute_bash is offered; the check below would prove nothing", p)
		}
		offered := agent.FirstTurnToolNames(rt.toolReg, plain.WithDenied(got...))
		for _, name := range got {
			if slices.Contains(offered, name) {
				t.Errorf("%s: a conversation started for an extension is offered %s", p, name)
			}
		}
		if !slices.Contains(offered, "code_view") {
			t.Errorf("%s: the denial took the ordinary tools away too: %v", p, offered)
		}
	}
}