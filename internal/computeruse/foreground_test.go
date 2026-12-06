package computeruse

import "testing"

func TestSnapshotForeground(t *testing.T) {
	if !Supported() {
		t.Skip("foreground snapshot requires Windows")
	}
	info, err := SnapshotForeground()
	if err != nil {
		t.Fatalf("SnapshotForeground failed: %v", err)
	}
	if info.IdleSecs < 0 {
		t.Fatalf("invalid negative IdleSecs: %d", info.IdleSecs)
	}
}
