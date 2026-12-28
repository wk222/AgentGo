package bridge

import (
	"log"
	"time"
)

// codetoolsIdleTimeout is how long a project box may sit unused before the
// sweeper closes it. Pressure eviction (pool full) is only the backstop: a
// project the agent glanced at once should not hold language servers alive
// until three other projects push it out. The active root is exempt — the
// desktop is watching it, and it is the project the user is actually in.
const codetoolsIdleTimeout = 30 * time.Minute

// codetoolsSweepInterval is how often the sweeper looks for idle boxes.
const codetoolsSweepInterval = 5 * time.Minute

// runSweeper is the toolbox's own reaper loop; it stops when Close closes
// stopSweep.
func (r *routingToolbox) runSweeper() {
	for {
		r.mu.Lock()
		if r.closed {
			r.mu.Unlock()
			return
		}
		every, timeout := r.sweepEvery, r.idleTimeout
		r.mu.Unlock()
		select {
		case <-r.stopSweep:
			return
		case <-time.After(every):
		}
		r.sweepIdle(timeout)
	}
}

// sweepIdle closes every box that has served nothing for longer than timeout.
// In-flight calls protect a box exactly as they do against pressure eviction.
func (r *routingToolbox) sweepIdle(timeout time.Duration) {
	r.mu.Lock()
	active := canonicalPoolKey(r.activeRoot())
	cutoff := time.Now().Add(-timeout).UnixNano()
	var victims []*pooledBox
	for key, pb := range r.boxes {
		if key == active || pb.closing.Load() || pb.refs.Load() > 0 {
			continue
		}
		if pb.lastUse.Load() < cutoff {
			pb.closing.Store(true)
			victims = append(victims, pb)
			delete(r.boxes, key)
		}
	}
	r.mu.Unlock()
	for _, pb := range victims {
		closeBoxAsync(pb)
		log.Printf("[codetools] idle timeout: closed %s", pb.root)
	}
}
