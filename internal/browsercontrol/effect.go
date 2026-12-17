package browsercontrol

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
)

// What an acting call (click, fill, press, scroll) did to the page, judged by
// comparing the page before the input with the page after it settled. It says
// what is observable, not whether the action was the right one.
const (
	EffectOpenedTab     = "opened_tab"        // a different tab is now in front
	EffectNavigated     = "navigated"         // same tab, a different address
	EffectPageChanged   = "page_changed"      // same address, different elements, values, focus, scroll or text
	EffectNoVisibleDiff = "no_visible_change" // nothing the snapshot shows differs
)

const noChangeNote = "The page shows no difference after this action: it may have had no effect, or its result may need more time. Take a browser_snapshot to check before repeating it; a repeated click can submit or buy twice."

// pageState is the page an action starts from.
type pageState struct{ target, url, digest string }

// digestOf is a short fingerprint of a rendered snapshot.
func digestOf(rendered string) string {
	sum := sha256.Sum256([]byte(rendered))
	return hex.EncodeToString(sum[:8])
}

// stateOf reads the page the way observe will, so the two can be compared. A
// page that cannot be read (a dialog is open, it is navigating) yields nil and
// the action simply goes without an effect verdict.
func (c *Controller) stateOf(ctx context.Context, t *tab) *pageState {
	raw, err := c.evalString(ctx, t, snapshotScript(120, defaultText))
	if err != nil {
		return nil
	}
	snap, err := parseSnapshot(raw)
	if err != nil {
		return nil
	}
	return &pageState{target: t.target, url: snap.URL, digest: digestOf(snap.render())}
}

// judge sets o.Effect from the state before the action, and adds the warning
// note when nothing changed. A nil before leaves the outcome unjudged.
func (o *Outcome) judge(before *pageState) {
	if before == nil {
		return
	}
	switch {
	case o.target != before.target:
		o.Effect = EffectOpenedTab
	case o.URL != before.url:
		o.Effect = EffectNavigated
	case o.digest != before.digest:
		o.Effect = EffectPageChanged
	default:
		o.Effect = EffectNoVisibleDiff
		o.Notes = append(o.Notes, noChangeNote)
	}
}

// observeActed describes the page after an acting call and judges the effect.
func (c *Controller) observeActed(ctx context.Context, t *tab, before *pageState, message string) (*Outcome, error) {
	o, err := c.observe(ctx, t, defaultText, message)
	if err == nil {
		o.judge(before)
	}
	return o, err
}
