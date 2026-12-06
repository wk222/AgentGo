package proactive

import "testing"

func TestMuteStore_AddListUnmute(t *testing.T) {
	dir := t.TempDir()
	ms := NewMuteStore(dir)

	if ms.IsMuted("k1") {
		t.Fatal("fresh key should not be muted")
	}
	if err := ms.Mute("k1", "Bash 审批提示"); err != nil {
		t.Fatal(err)
	}
	if !ms.IsMuted("k1") {
		t.Fatal("k1 should be muted")
	}

	// Re-open from disk to ensure persistence.
	ms2 := NewMuteStore(dir)
	if !ms2.IsMuted("k1") {
		t.Fatal("k1 should persist across reloads")
	}
	rules := ms2.List()
	if len(rules) != 1 || rules[0].Label != "Bash 审批提示" {
		t.Fatalf("unexpected rules: %+v", rules)
	}

	if err := ms2.Unmute("k1"); err != nil {
		t.Fatal(err)
	}
	if ms2.IsMuted("k1") {
		t.Fatal("k1 should be unmuted")
	}
}
