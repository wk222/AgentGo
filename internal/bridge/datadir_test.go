package bridge

import "testing"

func TestSetDataDirMovesTheDefaultLocationAndCanBeUndone(t *testing.T) {
	original := DefaultDataDir()
	t.Cleanup(func() { SetDataDir("") })

	dir := t.TempDir()
	SetDataDir(dir)
	if got := DefaultDataDir(); got != dir {
		t.Fatalf("DefaultDataDir() = %q after SetDataDir, want %q", got, dir)
	}

	SetDataDir("")
	if got := DefaultDataDir(); got != original {
		t.Fatalf("DefaultDataDir() = %q after reset, want the stock location %q", got, original)
	}
}
