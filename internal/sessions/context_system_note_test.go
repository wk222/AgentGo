package sessions

import (
	"context"
	"strings"
	"testing"

	"github.com/cloudwego/eino/schema"
)

// A runtime record is host context: the projection puts it in the system block,
// never in the user turns, and the rendered view keeps it on the next compile.
func TestSystemNoteRendersIntoTheSystemBlock(t *testing.T) {
	ctx := context.Background()
	view := CompileProjectedView([]*schema.Message{
		schema.UserMessage("把文件回退到上一轮"),
		SystemNoteMessage("【系统记录】文件已回退，请重新读取"),
		schema.AssistantMessage("好的", nil),
	}, CompileOptions{})
	msgs, err := view.Render(ctx)
	if err != nil || len(msgs) == 0 {
		t.Fatalf("render: %d msgs err=%v", len(msgs), err)
	}
	if msgs[0].Role != schema.System || !strings.Contains(msgs[0].Content, "文件已回退，请重新读取") {
		t.Fatalf("the record must be in the system block: %+v", msgs[0])
	}
	for _, m := range msgs {
		if m.Role == schema.User && strings.Contains(m.Content, "文件已回退") {
			t.Fatalf("the record must not become a user turn: %+v", m)
		}
	}

	// The rendered view is what the next model call receives: the record must
	// survive that recompile, exactly once.
	again, err := CompileProjectedView(msgs, CompileOptions{}).Render(ctx)
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, m := range again {
		seen += strings.Count(m.Content, "文件已回退，请重新读取")
	}
	if seen != 1 {
		t.Fatalf("the record must be kept exactly once after a recompile, saw %d", seen)
	}
}
