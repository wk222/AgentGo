package scheduler

import (
	"context"
	"sync"
	"time"
)

// Runner fires due jobs. onFire usually starts a taskhub chat job.
type Runner struct {
	store  *Store
	onFire func(ctx context.Context, job Job)
	stop   chan struct{}
	once   sync.Once
	tick   time.Duration

	mu   sync.Mutex
	hold func(job Job, now time.Time) (until time.Time, held bool)
}

// SetHold installs a check that runs before a due job fires: when it reports held, the job waits
// until the given time instead (quiet hours). Nothing is lost; the run happens when the hold ends.
func (r *Runner) SetHold(fn func(job Job, now time.Time) (until time.Time, held bool)) {
	r.mu.Lock()
	r.hold = fn
	r.mu.Unlock()
}

func (r *Runner) holdFn() func(Job, time.Time) (time.Time, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.hold
}

func NewRunner(store *Store, onFire func(ctx context.Context, job Job)) *Runner {
	return &Runner{store: store, onFire: onFire, stop: make(chan struct{}), tick: 30 * time.Second}
}

func (r *Runner) Start() {
	r.once.Do(func() {
		go r.loop()
	})
}

func (r *Runner) Stop() { close(r.stop) }

func (r *Runner) loop() {
	r.fireDue() // runs missed while the app was closed or the machine slept start right away
	ticker := time.NewTicker(r.tick)
	defer ticker.Stop()
	for {
		select {
		case <-r.stop:
			return
		case <-ticker.C:
			r.fireDue()
		}
	}
}

// fireDue claims and fires every job that is due. A job that was due several times while the
// machine slept fires once: the schedule resumes from now rather than replaying the backlog.
func (r *Runner) fireDue() {
	jobs, err := r.store.Due(r.store.now().Unix())
	if err != nil {
		return
	}
	hold := r.holdFn()
	for _, j := range jobs {
		if hold != nil {
			now := r.store.now()
			if until, held := hold(j, now); held {
				// Postponed, or already moved by another process: either way this job does not fire now,
				// and a failed write is retried on the next tick rather than breaking the quiet hours.
				_, _ = r.store.Hold(j, until)
				continue
			}
		}
		claimed, ok, err := r.store.Claim(j)
		if err != nil || !ok {
			continue
		}
		if r.onFire != nil {
			r.onFire(context.Background(), claimed)
		}
	}
}
