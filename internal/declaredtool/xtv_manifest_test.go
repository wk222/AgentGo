package declaredtool

import (
	"os"
	"testing"
)

// 校验 xtv 生成的 tools.json 能被 AgentGo 的声明式工具加载器收下（路径由 XTV_TOOLS_JSON 给出，没给就跳过）。
func TestXtvManifestLoads(t *testing.T) {
	path := os.Getenv("XTV_TOOLS_JSON")
	if path == "" {
		t.Skip("未设置 XTV_TOOLS_JSON")
	}
	m, err := LoadTools(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Tools) == 0 {
		t.Fatal("清单里没有工具")
	}
	problems, dups := ValidateManifest(m.Tools)
	for name, p := range problems {
		t.Errorf("%s: %s", name, p)
	}
	if len(dups) > 0 {
		t.Errorf("重名：%v", dups)
	}
	t.Logf("通过校验的工具数：%d", len(m.Tools))
}
