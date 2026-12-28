package contentvault

import (
	"context"
	"strings"
	"testing"
	"time"
)

func open(t *testing.T) *Vault {
	t.Helper()
	v, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestMintResolveRoundtrip(t *testing.T) {
	v := open(t)
	ctx := context.Background()
	ref, err := v.Mint(ctx, "lint", "通报正文：全县GDP 增长 5.2%")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(ref, "cref:lint:") {
		t.Fatalf("ref must carry the minter, got %q", ref)
	}
	got, err := v.Resolve(ctx, ref, "lint")
	if err != nil {
		t.Fatal(err)
	}
	if got != "通报正文：全县GDP 增长 5.2%" {
		t.Fatalf("content must come back byte-identical, got %q", got)
	}
}

func TestContentIsAddressedNotTranscribed(t *testing.T) {
	v := open(t)
	ctx := context.Background()
	ref, _ := v.Mint(ctx, "lint", "原文")
	// The model changing one character anywhere produces a different hash —
	// which is a reference to nothing.
	drifted := ref[:len(ref)-1] + "0"
	if drifted == ref {
		drifted = ref[:len(ref)-1] + "1"
	}
	if _, err := v.Resolve(ctx, drifted, "lint"); err == nil {
		t.Fatal("a drifted transcription must fail closed")
	}
}

func TestWrongMinterCannotSpendTheReceipt(t *testing.T) {
	v := open(t)
	ctx := context.Background()
	ref, _ := v.Mint(ctx, "lint", "审过的稿")
	if _, err := v.Resolve(ctx, ref, "selfseal"); err == nil {
		t.Fatal("a consumer demanding another minter must be refused")
	}
	// And the model cannot mint a valid "lint" receipt by itself: Mint with a
	// different minter yields a ref whose minter segment says so.
	selfRef, _ := v.Mint(ctx, "selfseal", "审过的稿")
	if strings.HasPrefix(selfRef, "cref:lint:") {
		t.Fatal("the minter segment must reflect who really sealed it")
	}
	if _, err := v.Resolve(ctx, selfRef, "lint"); err == nil {
		t.Fatal("self-sealed content must not pass as lint-vetted")
	}
}

func TestExpiry(t *testing.T) {
	v := open(t)
	v.SetTTL(time.Hour)
	ctx := context.Background()
	ref, _ := v.Mint(ctx, "lint", "x")
	v.now = func() time.Time { return time.Now().Add(2 * time.Hour) }
	if _, err := v.Resolve(ctx, ref, "lint"); err == nil || !strings.Contains(err.Error(), "过期") {
		t.Fatalf("expired entries must say so, got %v", err)
	}
}

func TestSurvivesReopen(t *testing.T) {
	dir := t.TempDir()
	v, _ := New(dir)
	ctx := context.Background()
	ref, _ := v.Mint(ctx, "lint", "重启前审过的稿")
	v2, _ := New(dir) // a restart
	got, err := v2.Resolve(ctx, ref, "lint")
	if err != nil || got != "重启前审过的稿" {
		t.Fatalf("entries must survive a restart: %v %q", err, got)
	}
}

func TestCorruptionFailsClosed(t *testing.T) {
	v := open(t)
	ctx := context.Background()
	ref, _ := v.Mint(ctx, "lint", "内容")
	// Tamper with the file: same key, different content bytes.
	g := strings.TrimPrefix(ref, "cref:lint:")
	raw, _ := v.Resolve(ctx, ref, "lint")
	_ = raw
	e := Entry{Ref: ref, Minter: "lint", Content: "篡改后的内容", At: time.Now()}
	writeTampered(t, v, g, e)
	if _, err := v.Resolve(ctx, ref, "lint"); err == nil {
		t.Fatal("tampered content must fail the integrity check")
	}
}
