//go:build !windows

package render

// DefaultBackends are the backends this platform has: none yet, so render_pptx is not offered here.
func DefaultBackends() []Backend { return nil }
