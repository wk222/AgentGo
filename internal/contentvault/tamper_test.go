package contentvault

import (
	"encoding/hex"
	"encoding/json"
	"os"
	"testing"
)

func writeTampered(t *testing.T, v *Vault, hexsum string, e Entry) {
	t.Helper()
	b, err := hex.DecodeString(hexsum)
	if err != nil || len(b) != 32 {
		t.Fatal("bad test fixture")
	}
	var sum [32]byte
	copy(sum[:], b)
	raw, _ := json.Marshal(e)
	if err := os.WriteFile(v.path(sum), raw, 0o600); err != nil {
		t.Fatal(err)
	}
}
