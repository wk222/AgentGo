package governance

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestApplyPatchIntentNamesFilesAndCountsLines(t *testing.T) {
	patch := "*** Begin Patch\n*** Add File: b/new.txt\n+one\n+two\n*** Update File: a.go\n*** Move to: c.go\n@@ f\n ctx\n-old\n+new\n*** Delete File: d.txt\n*** End Patch"
	args, _ := json.Marshal(map[string]string{"patch": patch})

	in := filePatchIntent("code_apply_patch", string(args))
	if in == nil {
		t.Fatal("no intent for apply_patch")
	}
	if want := []string{"a.go", "b/new.txt", "c.go", "d.txt"}; !reflect.DeepEqual(in.Files, want) {
		t.Fatalf("files = %v, want %v", in.Files, want)
	}
	if in.Kind != "apply_patch" || in.Added != 3 || in.Removed != 1 || in.Edits != 3 {
		t.Fatalf("intent = %+v", in)
	}
	again := filePatchIntent("apply_patch", string(args))
	if again == nil || again.Hash != in.Hash {
		t.Fatal("the same patch must hash the same under either tool name")
	}
}

func TestApplyPatchIntentIgnoresNonPatches(t *testing.T) {
	for _, args := range []string{`{}`, `{"patch":""}`, `{"patch":"nonsense"}`, `not json`} {
		if in := filePatchIntent("code_apply_patch", args); in != nil {
			t.Errorf("%s: got %+v", args, in)
		}
	}
}
