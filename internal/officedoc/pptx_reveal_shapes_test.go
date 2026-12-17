package officedoc

import (
	"encoding/xml"
	"strings"
	"testing"
)

func TestRevealShapesTimingOneClickPerStepWithTheRestAlongside(t *testing.T) {
	x := revealShapesTimingXML([]revealStep{
		{{id: 4, text: true}, {id: 5}},
		{{id: 6, text: true}},
	})
	if err := xml.Unmarshal([]byte(strings.Replace(x, "<p:timing>", `<p:timing xmlns:p="p">`, 1)), new(struct{})); err != nil {
		t.Fatalf("timing is not well-formed: %v", err)
	}
	if got := strings.Count(x, `nodeType="clickEffect"`); got != 2 {
		t.Errorf("clickEffect = %d, want one per step (2)", got)
	}
	if got := strings.Count(x, `nodeType="withEffect"`); got != 1 {
		t.Errorf("withEffect = %d, want the one extra shape of step 1", got)
	}
	if got := strings.Count(x, `<p:cond delay="indefinite"/>`); got != 2 {
		t.Errorf("indefinite waits = %d, want one per click", got)
	}
	for _, spid := range []string{"4", "5", "6"} {
		if !strings.Contains(x, `<p:spTgt spid="`+spid+`"/>`) {
			t.Errorf("shape %s is never targeted", spid)
		}
	}
	if !strings.Contains(x, `<p:bldP spid="4" grpId="0" animBg="1"/>`) || !strings.Contains(x, `<p:bldP spid="6" grpId="0" animBg="1"/>`) {
		t.Errorf("shapes with text need a build entry: %s", x)
	}
	if strings.Contains(x, `<p:bldP spid="5"`) || strings.Contains(x, `spid="5" grpId`) {
		t.Errorf("a plain shape must not get a build entry or grpId: %s", x)
	}
	ids := map[string]bool{}
	for _, part := range strings.Split(x, `<p:cTn id="`)[1:] {
		id := part[:strings.Index(part, `"`)]
		if ids[id] {
			t.Errorf("cTn id %s is used twice", id)
		}
		ids[id] = true
	}
}

func TestOverlapsTreatsAShapeOnAFilledPanelAsLayering(t *testing.T) {
	card := box{name: "card", x: 1, y: 1, w: 8, h: 1.2, filled: true}
	chip := box{name: "chip", x: 1.2, y: 1.3, w: 0.6, h: 0.6, text: true}
	if got := overlaps(1, []box{card, chip}); len(got) != 0 {
		t.Errorf("a number on a filled card is layering, got %v", got)
	}
	card.filled = false
	if got := overlaps(1, []box{card, chip}); len(got) != 1 {
		t.Errorf("the same shapes on an unfilled frame must still collide, got %v", got)
	}
	// Half outside the panel: a real collision even on a filled one.
	half := box{name: "half", x: 8.6, y: 1.3, w: 0.8, h: 0.6, text: true}
	if got := overlaps(1, []box{{name: "card", x: 1, y: 1, w: 8, h: 1.2, filled: true}, half}); len(got) != 1 {
		t.Errorf("a shape sticking out of the panel must be reported, got %v", got)
	}
}
