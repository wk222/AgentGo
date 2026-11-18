package browsercontrol

// browser_inspect: the page's own source as the browser holds it now (after scripts have run): the HTML of the page
// or of one part, an outline of how the elements nest, and the CSS that applies to an element. Only looking: the
// script reads the page and never changes it. Password inputs' value attributes and long data: addresses are left
// out, and script text is left out unless asked for.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

const (
	defaultInspectChars = 8000
	maxInspectChars     = 40000
	defaultOutlineDepth = 4
	maxOutlineDepth     = 12
)

// InspectQuery says what to read. What is "html" (default), "outline" or "styles".
type InspectQuery struct {
	Selector   string
	Ref        int // an element number from the latest snapshot, instead of a selector
	Frame      int // 1-based number of a same-site frame in the page; 0 is the page itself
	What       string
	Depth      int
	Properties []string
	Scripts    bool
	Offset     int
	MaxChars   int
}

// InspectItem is one element in a "styles" answer.
type InspectItem struct {
	Element    string            `json:"element"`
	Rect       map[string]int    `json:"rect,omitempty"`
	Attributes map[string]string `json:"attributes,omitempty"`
	Computed   map[string]string `json:"computed,omitempty"`
	Rules      []string          `json:"matched_rules,omitempty"`
	RulesCut   bool              `json:"matched_rules_cut,omitempty"`
}

// InspectResult is what Inspect returns before the text is paged.
type InspectResult struct {
	What       string
	Matches    int
	Text       string // html or outline, whole
	Total      int    // characters in Text
	Offset     int
	Truncated  bool
	Items      []InspectItem
	Unreadable int // style sheets of other sites, whose rules the browser does not let a page read
}

var defaultProps = []string{
	"display", "position", "visibility", "opacity", "z-index", "overflow", "width", "height", "margin", "padding",
	"border", "color", "background-color", "font-size", "font-weight", "font-family", "line-height", "text-align",
	"cursor", "pointer-events",
}

// Inspect reads the current page's source. It never starts a browser.
func (c *Controller) Inspect(ctx context.Context, q InspectQuery) (*InspectResult, error) {
	what := strings.ToLower(strings.TrimSpace(q.What))
	if what == "" {
		what = "html"
	}
	if what != "html" && what != "outline" && what != "styles" {
		return nil, fmt.Errorf("what must be html, outline or styles, not %q", q.What)
	}
	sel := strings.TrimSpace(q.Selector)
	if what == "styles" && sel == "" && q.Ref <= 0 {
		return nil, errors.New("styles needs a selector (a CSS selector such as .btn-primary or #save) or a ref from the snapshot: it describes one element")
	}
	depth := q.Depth
	if depth <= 0 {
		depth = defaultOutlineDepth
	}
	if depth > maxOutlineDepth {
		depth = maxOutlineDepth
	}
	props := q.Properties
	if len(props) == 0 {
		props = defaultProps
	}
	args, _ := json.Marshal(map[string]any{"what": what, "selector": sel, "ref": q.Ref, "frame": q.Frame, "depth": depth, "props": props, "scripts": q.Scripts})

	var res *InspectResult
	_, err := c.run(ctx, false, func(ctx context.Context, t *tab) (*Outcome, error) {
		raw, err := c.evalString(ctx, t, "("+inspectScript+")("+string(args)+")")
		if err != nil {
			return nil, err
		}
		var out struct {
			Error      string        `json:"error"`
			Matches    int           `json:"matches"`
			Text       string        `json:"text"`
			Items      []InspectItem `json:"items"`
			Unreadable int           `json:"unreadable"`
		}
		if err := json.Unmarshal([]byte(raw), &out); err != nil {
			return nil, fmt.Errorf("the page gave an unreadable answer: %w", err)
		}
		if out.Error != "" {
			return nil, errors.New(out.Error)
		}
		res = &InspectResult{What: what, Matches: out.Matches, Items: out.Items, Unreadable: out.Unreadable}
		res.Text, res.Total, res.Offset, res.Truncated = pageText(out.Text, q.Offset, q.MaxChars)
		return &Outcome{}, nil
	})
	return res, err
}

// pageText returns max characters of s from offset on (in characters, not bytes), with the whole length.
func pageText(s string, offset, max int) (text string, total, off int, truncated bool) {
	r := []rune(s)
	total = len(r)
	if max <= 0 {
		max = defaultInspectChars
	}
	if max > maxInspectChars {
		max = maxInspectChars
	}
	if offset < 0 {
		offset = 0
	}
	if offset > total {
		offset = total
	}
	end := offset + max
	if end > total {
		end = total
	}
	return string(r[offset:end]), total, offset, end < total
}

// inspectScript takes the arguments as one object and answers a JSON string.
const inspectScript = `function(A){` + jsHelpers + `
function fail(m) { return JSON.stringify({ error: m }); }
function tagOf(el) {
  var s = el.tagName.toLowerCase();
  if (el.id) s += '#' + el.id;
  var c = (typeof el.className === 'string' ? el.className : '').trim().split(/\s+/).filter(Boolean).slice(0, 3);
  if (c.length) s += '.' + c.join('.');
  return s;
}
function cleanCopy(el) {
  var c = el.cloneNode(true);
  var pw = Array.prototype.slice.call(c.querySelectorAll('input[type=password]'));
  if (c.matches && c.matches('input[type=password]')) pw.push(c);
  pw.forEach(function (p) { if (p.hasAttribute('value')) p.setAttribute('value', '[hidden]'); });
  if (!A.scripts) {
    Array.prototype.forEach.call(c.querySelectorAll('script'), function (s) {
      var n = s.textContent.length;
      if (n) s.textContent = '/* ' + n + ' characters of script left out; pass include_scripts=true to read it */';
    });
  }
  var all = Array.prototype.slice.call(c.querySelectorAll('*')); all.push(c);
  all.forEach(function (e) {
    Array.prototype.slice.call(e.attributes || []).forEach(function (a) {
      if (/^data:/i.test(a.value) && a.value.length > 100) {
        e.setAttribute(a.name, a.value.slice(0, a.value.indexOf(',') + 1) + '…(' + a.value.length + ' characters)');
      }
    });
  });
  return c.outerHTML;
}
function outline(root, maxDepth) {
  var lines = [], count = 0, LIMIT = 300;
  function walk(el, d) {
    if (count >= LIMIT) return;
    count++;
    var kids = Array.prototype.filter.call(el.children, function (k) { return !/^(SCRIPT|STYLE|NOSCRIPT|TEMPLATE)$/i.test(k.tagName); });
    var role = el.getAttribute('role');
    var label = el.getAttribute('aria-label') || el.getAttribute('name') || el.getAttribute('placeholder') || el.getAttribute('title') || '';
    var own = '';
    for (var n = el.firstChild; n; n = n.nextSibling) if (n.nodeType === 3) own += n.nodeValue;
    own = squash(own, 50);
    var line = new Array(d + 1).join('  ') + tagOf(el) + (role ? ' [role=' + role + ']' : '') + (label ? ' (' + squash(label, 40) + ')' : '') + (own ? ' "' + own + '"' : '');
    try { if (el.ownerDocument.defaultView.getComputedStyle(el).display === 'none') line += ' [display:none]'; } catch (e) {}
    if (d >= maxDepth) {
      if (kids.length) line += ' …' + kids.length + ' children';
      lines.push(line);
      return;
    }
    lines.push(line);
    kids.forEach(function (k) { walk(k, d + 1); });
  }
  walk(root, 0);
  if (count >= LIMIT) lines.push('… (outline cut at ' + LIMIT + ' elements; pass a selector to look inside one part)');
  return lines.join('\n');
}
function matchedRules(el, doc) {
  var out = [], cut = false, unreadable = 0, MAXR = 40;
  function walkRules(rules, label) {
    for (var i = 0; i < rules.length && !cut; i++) {
      var r = rules[i];
      if (r.type === 1) {
        var hit = false;
        try { hit = el.matches(r.selectorText); } catch (e) {}
        if (hit) {
          if (out.length >= MAXR) { cut = true; return; }
          out.push(squash(label + ' ' + r.cssText, 600));
        }
      } else if (r.cssRules && (r.type === 4 || r.type === 12)) {
        walkRules(r.cssRules, label + ' ' + (r.conditionText || (r.media && r.media.mediaText) || '@rule'));
      }
    }
  }
  var sheets = doc.styleSheets;
  for (var s = 0; s < sheets.length && !cut; s++) {
    var rules = null;
    try { rules = sheets[s].cssRules; } catch (e) { unreadable++; continue; }
    walkRules(rules, '[' + (sheets[s].href ? sheets[s].href.replace(/^https?:\/\/[^/]+/, '') : '<style>') + ']');
  }
  return { rules: out, cut: cut, unreadable: unreadable };
}
try {
  var doc = document;
  if (A.frame > 0) {
    var fs = document.querySelectorAll('iframe,frame');
    var f = fs[A.frame - 1];
    if (!f) return fail('there is no frame number ' + A.frame + ' (the page has ' + fs.length + ')');
    try { doc = f.contentDocument; } catch (e) { doc = null; }
    if (!doc) return fail('frame ' + A.frame + ' belongs to another site; its content cannot be read');
  }
  var els;
  if (A.ref > 0) {
    var r = refEl(A.ref);
    if (r.error) return fail(r.error);
    els = [r.el];
  } else if (A.selector) {
    try { els = Array.prototype.slice.call(doc.querySelectorAll(A.selector)); } catch (e) { return fail('not a valid CSS selector: ' + A.selector); }
    if (!els.length) return fail('nothing on the page matches ' + A.selector);
  } else {
    els = [doc.documentElement];
  }
  var res = { matches: els.length };
  if (A.what === 'html') {
    res.text = els.slice(0, 5).map(cleanCopy).join('\n<!-- next match -->\n');
  } else if (A.what === 'outline') {
    res.text = els.slice(0, 5).map(function (e) { return outline(e, A.depth); }).join('\n--- next match ---\n');
  } else {
    res.items = []; res.unreadable = 0;
    els.slice(0, 3).forEach(function (el) {
      var win = el.ownerDocument.defaultView, cs = win.getComputedStyle(el), comp = {};
      A.props.forEach(function (p) { comp[p] = cs.getPropertyValue(p); });
      var rc = el.getBoundingClientRect(), attrs = {};
      Array.prototype.forEach.call(el.attributes, function (a) {
        attrs[a.name] = (el.matches('input[type=password]') && a.name === 'value') ? '[hidden]' : squash(a.value, 200);
      });
      var m = matchedRules(el, el.ownerDocument);
      res.unreadable = Math.max(res.unreadable, m.unreadable);
      res.items.push({
        element: tagOf(el),
        rect: { x: Math.round(rc.left), y: Math.round(rc.top), width: Math.round(rc.width), height: Math.round(rc.height) },
        attributes: attrs, computed: comp, matched_rules: m.rules, matched_rules_cut: m.cut
      });
    });
  }
  return JSON.stringify(res);
} catch (e) {
  return fail('could not read the page: ' + String(e && e.message || e));
}
}`
