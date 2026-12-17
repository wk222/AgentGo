package computeruse

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// uiAction runs the accessibility actions. They share the Controller's Stop,
// busy-lock and secure-desktop gates with pixel input, but need no prior
// screenshot: elements are addressed by id or by name, not by coordinate.
func (c *Controller) uiAction(ctx context.Context, act string, req Request) (*Result, error) {
	if c.ui == nil {
		return nil, NewError(CodeUnsupported, "this system has no accessibility channel; use screenshot with click, type and key instead")
	}
	target := UITarget{Window: req.Window}
	depth := uiDepth(req.MaxDepth)

	if act == "ui_tree" {
		title, nodes, err := c.ui.Tree(target, depth)
		if err != nil {
			return nil, AsError(err)
		}
		if len(nodes) <= 1 {
			c.forgetTree() // nothing addressable was shown, so no ids to check
			return &Result{Text: fmt.Sprintf("Window %q exposes no accessibility tree (the app draws its own UI). Use screenshot with pixel actions for it.", title)}, nil
		}
		c.rememberTree(req.Window, depth, nodes)
		return &Result{Text: formatTree(title, nodes, c.frame)}, nil
	}

	sel := UISelector{ID: req.ElementID, Role: req.Role, Name: req.Name, NameExact: req.NameExact, AutomationID: req.AutomationID}
	if sel.Empty() && act == "ui_focus" && strings.TrimSpace(req.Window) != "" {
		return c.raiseOnly(req.Window)
	}
	if sel.Empty() {
		return nil, NewError(CodeInvalidArguments, "say which element: element_id from ui_tree, or role and/or name, name_exact, automation_id")
	}
	if e := c.sub.Preflight(false, 0, 0); e != nil {
		return nil, e
	}

	var kind UIAction
	switch act {
	case "ui_press":
		kind = UIPress
	case "ui_set_value":
		kind = UISetValue
	case "ui_read":
		kind = UIRead
	default:
		kind = UIFocus
	}

	// An id is only meaningful next to the tree it came from. When the model
	// read that tree, compare the live element with it before sending input;
	// a control that changed role, name or automation id is refused instead
	// of being pressed blind.
	var expect *UINode
	if req.ElementID != nil {
		expect = c.expectedNode(req.Window, depth, *req.ElementID)
	}
	// ui_focus with a window also brings that window to the front: key and type
	// reach only the window in front, so focusing a control in a covered window
	// would otherwise leave the next keys going somewhere else. When Windows
	// refuses, the control is still focused and the result says the window is
	// not in front.
	var raiseNote string
	if kind == UIFocus && strings.TrimSpace(req.Window) != "" {
		if r, ok := c.sub.(WindowRaiser); ok {
			if err := r.RaiseWindow(req.Window); err != nil {
				raiseNote = " The window could not be brought to the front: " + AsError(err).Message + "."
			} else {
				raiseNote = " The window is now in front."
			}
		}
	}
	var before beforeShot
	if kind != UIRead {
		before = c.grabFor(req.Window)
	}
	node, note, err := c.ui.Act(target, depth, sel, kind, req.Value, expect)
	if err != nil && kind == UIPress && errors.Is(err, ErrNoPattern) {
		return c.pressByPixel(ctx, node, before, req.Window)
	}
	if err != nil {
		return nil, AsError(err)
	}

	what := fmt.Sprintf("%s [%s] %q (id %d)", act, node.Role, oneLine(node.Name, 60), node.ID)
	switch kind {
	case UIRead:
		return &Result{Text: fmt.Sprintf("%s value: %q", what, note)}, nil
	case UISetValue:
		return c.afterInput(ctx, fmt.Sprintf("%s: %s to %q.", what, note, oneLine(req.Value, 80)), before)
	}
	return c.afterInput(ctx, fmt.Sprintf("%s: %s.%s", what, note, raiseNote), before)
}

// raiseOnly is ui_focus with a window and no element: just bring the window to
// the front, which is what a model wants before typing into it.
func (c *Controller) raiseOnly(window string) (*Result, error) {
	r, ok := c.sub.(WindowRaiser)
	if !ok {
		return nil, NewError(CodeUnsupported, "bringing a window to the front is not supported on this system; say which element to focus")
	}
	if err := r.RaiseWindow(window); err != nil {
		return nil, AsError(err)
	}
	return &Result{Text: fmt.Sprintf("Window %q is now in front.", window)}, nil
}

// pressByPixel is ui_press's fallback for an element with no actionable
// pattern (common in Qt and custom-drawn controls): click its center.
func (c *Controller) pressByPixel(ctx context.Context, n UINode, before beforeShot, window string) (*Result, error) {
	if n.Rect.Empty() {
		return nil, NewError(CodeInvalidArguments, "element %d (%q) has no actionable pattern and no on-screen area to click", n.ID, oneLine(n.Name, 60))
	}
	x, y := n.Rect.Center()
	w, h, err := c.sub.ScreenSize()
	if err != nil {
		return nil, NewError(CodeCaptureFailed, "reading the display size: %v", err)
	}
	if x < 0 || y < 0 || x >= float64(w) || y >= float64(h) {
		return nil, NewError(CodeInvalidArguments, "element %d (%q) is off the display at (%.0f,%.0f); scroll it into view first", n.ID, oneLine(n.Name, 60), x, y)
	}
	if e := c.sub.Preflight(true, x, y); e != nil {
		return nil, e
	}
	// A pixel click lands on whatever is on top at that point. When another
	// window covers the element it would press that window's control instead.
	if p, ok := c.sub.(WindowPointProbe); ok {
		if in, err := p.PointInWindow(window, x, y); err == nil && !in {
			return nil, NewError(CodeInvalidArguments,
				"element %d (%q) has no accessibility action, and another window covers it at (%.0f,%.0f), so a pixel click would press that window instead. Bring the window to the front (ui_focus or alt+tab), then ui_press again; nothing was clicked",
				n.ID, oneLine(n.Name, 60), x, y)
		}
	}
	if err := c.sub.Click("left", x, y, 1); err != nil {
		return nil, AsError(err)
	}
	return c.afterInput(ctx, fmt.Sprintf("ui_press [%s] %q (id %d): no accessibility pattern, so clicked its center at screen (%.0f, %.0f).",
		n.Role, oneLine(n.Name, 60), n.ID, x, y), before)
}
