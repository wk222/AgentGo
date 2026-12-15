package agent

import (
	"context"
	"testing"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/components/tool/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type compositeProbeIn struct {
	Name  string            `json:"name"`
	Paths []string          `json:"paths,omitempty"`
	Nums  []int             `json:"nums,omitempty"`
	Env   map[string]string `json:"env,omitempty"`
}

func compositeKinds(t *testing.T) *argKindRegistry {
	t.Helper()
	probe, err := utils.InferTool("composite_probe", "probe",
		func(_ context.Context, in compositeProbeIn) (compositeProbeIn, error) { return in, nil })
	require.NoError(t, err)
	k := &argKindRegistry{}
	k.load(context.Background(), []tool.BaseTool{probe})
	return k
}

// 模型常把列表/对象写成“JSON 字符串”，或把单个字符串当作字符串列表；schema 声明了 array/object 时意思只有一个。
func TestAListOrObjectWrittenAsAStringIsReadAsWhatTheSchemaDeclares(t *testing.T) {
	k := compositeKinds(t)
	got := k.coerce("composite_probe", `{"name":"x","paths":"[\"a\",\"b\"]","nums":"[1,2]","env":"{\"K\":\"V\"}"}`)
	assert.JSONEq(t, `{"name":"x","paths":["a","b"],"nums":[1,2],"env":{"K":"V"}}`, got)
	// 单个字符串给字符串列表 -> 单元素列表
	got = k.coerce("composite_probe", `{"paths":"src/main.go"}`)
	assert.JSONEq(t, `{"paths":["src/main.go"]}`, got)
}

// 不该动的：string 字段里的 JSON 文本、已经是数组/对象、非字符串列表的裸词、坏 JSON。
func TestCompositeHealNeverTouchesWhatItShouldNot(t *testing.T) {
	k := compositeKinds(t)
	for _, in := range []string{
		`{"name":"[1,2]"}`,
		`{"paths":["a"],"env":{"K":"V"}}`,
		`{"nums":"three"}`,
		`{"paths":"[\"a\""}`,
		`{"env":"not json"}`,
		`{"paths":""}`,
	} {
		assert.Equal(t, in, k.coerce("composite_probe", in), "rewritten: %s", in)
	}
}
