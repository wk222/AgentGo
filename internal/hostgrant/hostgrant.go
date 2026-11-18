// Package hostgrant is the list of private-network hosts a person has allowed the browser tools to open.
//
// The browser refuses private and special-use addresses (an intranet OA, a ticket system) unless the host is allowed,
// because a web page is not trusted and must not be able to send the agent to other systems inside the company. The
// allowance is a decision for the person, so it is made where they can see it: when the agent first tries to open such
// a host the call is held for approval (governance.HostPolicyStage), and approving it adds the host here, saved for
// next time. The settings page shows and edits the same list.
//
// The package knows nothing about browsers or approvals; the browser plugin supplies the classifier that says
// whether an address needs a decision, and governance and the settings page use the list.
package hostgrant

import (
	"context"
	"net/url"
	"sort"
	"strings"
	"sync"
)

// Classifier says whether opening raw (a URL) needs the person's decision, and for which host.
type Classifier func(ctx context.Context, raw string) (host string, needs bool)

// Registry holds the allowed hosts. Safe for concurrent use.
type Registry struct {
	mu       sync.RWMutex
	hosts    map[string]bool
	onChange func(hosts []string)
	classify Classifier
}

// Default is the process-wide list the browser plugin, governance and settings share.
var Default = New()

func New() *Registry { return &Registry{hosts: map[string]bool{}} }

// Normalize reduces a host name or IP to the form the list stores: lower case, no brackets, no trailing dot.
func Normalize(host string) string {
	return strings.TrimSuffix(strings.Trim(strings.ToLower(strings.TrimSpace(host)), "[]"), ".")
}

// HostOf is the normalised host of a URL, or "" when raw is not an absolute http(s) URL with a host.
func HostOf(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u == nil || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	return Normalize(u.Hostname())
}

// Allowed reports whether host is on the list.
func (r *Registry) Allowed(host string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.hosts[Normalize(host)]
}

// List returns the allowed hosts, sorted.
func (r *Registry) List() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.listLocked()
}

func (r *Registry) listLocked() []string {
	out := make([]string, 0, len(r.hosts))
	for h := range r.hosts {
		out = append(out, h)
	}
	sort.Strings(out)
	return out
}

// Grant adds host and tells the change listener (which saves the list). It reports whether the host was new.
func (r *Registry) Grant(host string) bool {
	host = Normalize(host)
	if host == "" {
		return false
	}
	r.mu.Lock()
	if r.hosts[host] {
		r.mu.Unlock()
		return false
	}
	r.hosts[host] = true
	list, fn := r.listLocked(), r.onChange
	r.mu.Unlock()
	if fn != nil {
		fn(list)
	}
	return true
}

// Replace sets the whole list without telling the change listener: it is for loading what was saved and for the
// settings page, which saves the list itself.
func (r *Registry) Replace(hosts []string) {
	next := map[string]bool{}
	for _, h := range hosts {
		if h = Normalize(h); h != "" {
			next[h] = true
		}
	}
	r.mu.Lock()
	r.hosts = next
	r.mu.Unlock()
}

// OnChange sets the function called with the new list after Grant adds a host.
func (r *Registry) OnChange(fn func(hosts []string)) {
	r.mu.Lock()
	r.onChange = fn
	r.mu.Unlock()
}

// SetClassifier installs (or, with nil, removes) the check that says whether an address needs a decision.
func (r *Registry) SetClassifier(c Classifier) {
	r.mu.Lock()
	r.classify = c
	r.mu.Unlock()
}

// NeedsGrant reports whether opening raw needs the person's decision. With no classifier installed (no browser tools
// running) nothing needs one.
func (r *Registry) NeedsGrant(ctx context.Context, raw string) (host string, needs bool) {
	r.mu.RLock()
	c := r.classify
	r.mu.RUnlock()
	if c == nil {
		return "", false
	}
	return c(ctx, raw)
}
