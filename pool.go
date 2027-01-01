package tiled

import (
	"sync"
	"time"
)

// workerPool is a simple fixed-size goroutine pool.
//
// It replaces the external routinepool dependency, which had serious flaws:
//   - its controller goroutine busy-spins (select with a default branch) and
//     burns CPU for the whole lifetime of the pool;
//   - Wait/WaitIdleTimeout hold the pool mutex while sleeping, which deadlocks
//     Stop and blocks every other entry point;
//   - a panicking worker can block forever sending a recovery signal to a
//     controller that has already exited.
//
// Design here:
//   - a fixed set of workers consumes tasks from a buffered channel;
//   - a pending counter (guarded by mu + cond) tracks submitted-but-unfinished
//     tasks, so waiting is event-driven instead of polling;
//   - Stop closes a stop channel, workers drain-exit and waiters are woken.
type workerPool struct {
	tasks chan func()

	mu      sync.Mutex
	cond    *sync.Cond
	pending int // tasks submitted but not finished

	stopCh   chan struct{}
	stopOnce sync.Once
	wg       sync.WaitGroup
}

func newWorkerPool(workers int) *workerPool {
	if workers < 1 {
		workers = 1
	}
	p := &workerPool{
		// capacity == workers is enough: the tiled scheduler never submits
		// more than ConcurrentTasks tasks at once.
		tasks:  make(chan func(), workers),
		stopCh: make(chan struct{}),
	}
	p.cond = sync.NewCond(&p.mu)
	p.wg.Add(workers)
	for i := 0; i < workers; i++ {
		go p.worker()
	}
	return p
}

func (p *workerPool) worker() {
	defer p.wg.Done()
	for {
		select {
		case <-p.stopCh:
			return
		case f := <-p.tasks:
			p.run(f)
		}
	}
}

func (p *workerPool) run(f func()) {
	defer func() {
		// recover so a panicking task cannot take the worker down; the
		// pending counter is still decremented and waiters are woken.
		_ = recover()
		p.mu.Lock()
		p.pending--
		p.cond.Broadcast()
		p.mu.Unlock()
	}()
	f()
}

// AddTask submits a task to the pool. It returns false if the pool has been
// stopped, in which case the task is discarded.
func (p *workerPool) AddTask(f func()) bool {
	if f == nil {
		return false
	}
	p.mu.Lock()
	select {
	case <-p.stopCh:
		p.mu.Unlock()
		return false
	default:
	}
	p.pending++
	p.mu.Unlock()

	select {
	case p.tasks <- f:
		// Stop may have raced with the send; re-check and discard the task
		select {
		case <-p.stopCh:
			p.mu.Lock()
			p.pending--
			p.cond.Broadcast()
			p.mu.Unlock()
			return false
		default:
		}
		return true
	case <-p.stopCh:
		p.mu.Lock()
		p.pending--
		p.cond.Broadcast()
		p.mu.Unlock()
		return false
	}
}

// WaitIdleTimeout waits until all pending tasks are finished and the pool
// stays idle for the given duration. It returns false if the pool was stopped
// while waiting.
func (p *workerPool) WaitIdleTimeout(idleTimeout time.Duration) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	idle := false
	for {
		// wait until no pending tasks
		for p.pending > 0 {
			p.cond.Wait()
			idle = false
		}
		if idle {
			return true
		}
		// start an idle window; a timer wakes us up to re-check
		timer := time.AfterFunc(idleTimeout, func() {
			p.mu.Lock()
			p.cond.Broadcast()
			p.mu.Unlock()
		})
		p.cond.Wait()
		timer.Stop()
		if p.pending > 0 {
			idle = false
			continue
		}
		idle = true
	}
}

// Stop stops all workers immediately, dropping queued tasks. It waits for the
// running tasks to return.
func (p *workerPool) Stop() {
	p.stopOnce.Do(func() {
		close(p.stopCh)
		p.mu.Lock()
		p.pending = 0
		p.cond.Broadcast()
		p.mu.Unlock()
		p.wg.Wait()
	})
}
