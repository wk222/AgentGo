package officedoc

import (
	"strings"
	"testing"
)

// The card layout, the click-reveal on cards and the contrast repair change what a deck looks like without a new
// option; the skills have to say so, or the model keeps padding short pages and chasing the repaired colours.
func TestPptxSkillsDescribeCardsRevealAndContrastRepair(t *testing.T) {
	pptx := skillText(t, "office-pptx")
	for _, want := range []string{"卡片", "子要点", "`adjusted`"} {
		if !strings.Contains(pptx, want) {
			t.Errorf("office-pptx does not mention %s", want)
		}
	}
	if !strings.Contains(skillText(t, "office-pptx-svg"), "`adjusted`") {
		t.Error("office-pptx-svg does not say the contrast is repaired and reported in `adjusted`")
	}
	if n := len(pptx); n > 16000-2000 {
		t.Errorf("office-pptx is %d bytes; keep 2000 bytes of headroom under the 16000 cap", n)
	}
}
