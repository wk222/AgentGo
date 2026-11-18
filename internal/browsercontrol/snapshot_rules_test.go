package browsercontrol

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// What the snapshot must leave out, learned from browser-ai (MIT): a control that is disabled, inside an aria-hidden or
// inert subtree, or invisible by checkVisibility() is on screen but cannot be operated. Listing it makes the model click
// and see nothing happen, and then repeat the same click.
const hiddenPage = `<!doctype html><meta charset="utf-8">
<title>hidden things</title>
<body>
  <button>Plain button</button>

  <button disabled>Disabled by attribute</button>
  <button aria-disabled="true">Disabled by aria</button>
  <span aria-disabled="true"><button>Inside aria-disabled</button></span>

  <div aria-hidden="true"><button>Inside aria-hidden</button></div>
  <div inert><button>Inside inert</button></div>

  <button style="display:none">Display none</button>
  <button style="visibility:hidden">Visibility hidden</button>
  <button style="opacity:0">Opacity zero</button>
  <div style="content-visibility:hidden"><button>Content visibility hidden</button></div>

  <div role="grid"><div role="gridcell"><button>Cell button</button></div></div>

  <div role="menu">
    <div role="menuitemradio" tabindex="0">Menu radio</div>
  </div>

  <input type="search" aria-label="Search box">
  <input type="number" aria-label="Quantity">
</body>`

func TestSnapshotLeavesOutWhatCannotBeOperated(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(hiddenPage))
	}))
	defer srv.Close()

	c := newTestController(t)
	out, err := c.Open(opCtx(t), srv.URL+"/")
	if err != nil {
		t.Fatal(err)
	}
	snap := out.Snapshot

	// The one that works is listed.
	if !strings.Contains(snap, `"Plain button"`) {
		t.Fatalf("the plain button is missing:\n%s", snap)
	}
	// Everything that cannot be operated is left out of the element list. (Its text may still appear in
	// "Page text": that section says what a person would read, and checkVisibility is about operating.)
	elementList := snap
	if i := strings.Index(snap, "Page text:"); i >= 0 {
		elementList = snap[:i]
	}
	for _, name := range []string{
		"Disabled by attribute", "Disabled by aria", "Inside aria-disabled",
		"Inside aria-hidden", "Inside inert",
		"Display none", "Visibility hidden", "Opacity zero", "Content visibility hidden",
	} {
		if strings.Contains(elementList, name) {
			t.Errorf("%q is listed as an element although it cannot be operated:\n%s", name, snap)
		}
	}
	// The grid wrapper is skipped; the button inside it is the target. Roles the model needs are named correctly.
	if strings.Contains(snap, `gridcell`) {
		t.Errorf("a gridcell that only wraps a button should not be listed:\n%s", snap)
	}
	if !strings.Contains(snap, "Cell button") {
		t.Errorf("the button inside the grid cell is missing:\n%s", snap)
	}
	if !strings.Contains(snap, "menuitemradio") {
		t.Errorf("a menuitemradio should be listed:\n%s", snap)
	}
	if !strings.Contains(snap, "searchbox") || !strings.Contains(snap, "spinbutton") {
		t.Errorf("search and number inputs should read as searchbox and spinbutton:\n%s", snap)
	}
}
