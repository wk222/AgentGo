package browsercontrol

import (
	"bytes"
	"image"
	_ "image/jpeg"
	"testing"
)

func TestViewportSizesAreKeptInRange(t *testing.T) {
	for _, c := range []struct{ in, lo, hi, want int }{
		{100, minViewW, maxViewW, minViewW}, {5000, minViewW, maxViewW, maxViewW}, {900, minViewW, maxViewW, 900},
		{0, minViewH, maxViewH, minViewH}, {99999, minViewH, maxViewH, maxViewH},
	} {
		if got := clampInt(c.in, c.lo, c.hi); got != c.want {
			t.Errorf("clampInt(%d) = %d, want %d", c.in, got, c.want)
		}
	}
}

func TestAWindowedBrowserKeepsItsOwnSize(t *testing.T) {
	c := New(Config{Headless: false})
	if err := c.SetViewport(opCtx(t), 800, 600); err != nil {
		t.Fatal(err)
	}
	if c.viewW != 0 {
		t.Fatal("a browser with its own window was resized")
	}
}

// With a real browser: the picture of the page has the size the column asked for, now and after the page changes.
func TestThePageIsDrawnAtTheSizeOfTheColumn(t *testing.T) {
	c := newTestController(t)
	srv := ajaxServer(t)
	ctx := opCtx(t)
	if _, err := c.Open(ctx, srv.URL+"/"); err != nil {
		t.Fatal(err)
	}
	width := func() int {
		t.Helper()
		f, err := c.Frame(ctx)
		if err != nil || len(f.JPEG) == 0 {
			t.Fatalf("%v %+v", err, f)
		}
		cfg, _, err := image.DecodeConfig(bytes.NewReader(f.JPEG))
		if err != nil {
			t.Fatal(err)
		}
		return cfg.Width
	}
	if err := c.SetViewport(ctx, 700, 500); err != nil {
		t.Fatal(err)
	}
	if got := width(); got != 700 {
		t.Fatalf("picture is %d wide, want 700", got)
	}
	if err := c.SetViewport(ctx, 1100, 700); err != nil {
		t.Fatal(err)
	}
	if got := width(); got != 1100 {
		t.Fatalf("picture is %d wide, want 1100", got)
	}
	// A page opened later is laid out at the same size.
	if _, err := c.Open(ctx, srv.URL+"/api/orders?id=1"); err != nil {
		t.Fatal(err)
	}
	if got := width(); got != 1100 {
		t.Fatalf("after navigating the picture is %d wide, want 1100", got)
	}
}
