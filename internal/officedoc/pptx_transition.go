package officedoc

import (
	"fmt"
	"strings"
)

// slideEnd closes every slide this package writes. Parts that must come after the shape tree and the colour map (the
// transition, then the animations) are put in front of it.
const slideEnd = `</p:sld>`

// transitions are the entrance effects a slide can ask for: plain <p:transition> children that every PowerPoint
// version since 2007 and WPS read. The newer p14 transitions need an AlternateContent wrapper and are left out.
var transitions = map[string]string{
	"fade": `<p:fade/>`,
	"push": `<p:push dir="l"/>`,
	"wipe": `<p:wipe dir="l"/>`,
}

// transitionXML is the <p:transition> element for a name, or "" for none.
func transitionXML(name string) (string, error) {
	name = strings.ToLower(strings.TrimSpace(name))
	if name == "" || name == "none" {
		return "", nil
	}
	body, ok := transitions[name]
	if !ok {
		return "", fmt.Errorf("transition %q must be one of fade, push, wipe, none", name)
	}
	return `<p:transition spd="med">` + body + `</p:transition>`, nil
}

// attach adds an element that follows <p:clrMapOvr> in a slide, after anything attached before it. The caller keeps
// the schema order (transition before timing) by attaching in that order.
func (s *slide) attach(fragment string) error {
	if fragment == "" {
		return nil
	}
	if !strings.HasSuffix(s.xml, slideEnd) || !strings.Contains(s.xml, `</p:clrMapOvr>`) {
		return fmt.Errorf("slide %q does not end the way the generator writes slides", s.title)
	}
	s.xml = strings.TrimSuffix(s.xml, slideEnd) + fragment + slideEnd
	return nil
}
