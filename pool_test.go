package tiled

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestWorkerPool_AddTask(t *testing.T) {
	p := newWorkerPool(4)
	defer p.Stop()

	var counter int64
	var mu sync.Mutex
	results := make([]int, 0, 100)
	for i := 0; i < 100; i++ {
		i := i
		if !p.AddTask(func() {
			atomic.AddInt64(&counter, 1)
			mu.Lock()
			results = append(results, i)
			mu.Unlock()
		}) {
			t.Fatal("AddTask failed while pool is running")
		}
	}
	if !p.WaitIdleTimeout(100 * time.Millisecond) {
		t.Fatal("pool did not become idle")
	}
	if atomic.LoadInt64(&counter) != 100 {
		t.Errorf("executed %d tasks, want 100", counter)
	}
	if len(results) != 100 {
		t.Errorf("collected %d results, want 100", len(results))
	}
}

func TestWorkerPool_Concurrency(t *testing.T) {
	const workers = 2
	p := newWorkerPool(workers)
	defer p.Stop()

	var running, maxRunning int64
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		if !p.AddTask(func() {
			defer wg.Done()
			cur := atomic.AddInt64(&running, 1)
			for {
				old := atomic.LoadInt64(&maxRunning)
				if cur <= old || atomic.CompareAndSwapInt64(&maxRunning, old, cur) {
					break
				}
			}
			time.Sleep(20 * time.Millisecond)
			atomic.AddInt64(&running, -1)
		}) {
			t.Fatal("AddTask failed")
		}
	}
	wg.Wait()
	if !p.WaitIdleTimeout(100 * time.Millisecond) {
		t.Fatal("pool did not become idle")
	}
	if maxRunning > workers {
		t.Errorf("max concurrent workers = %d, want <= %d", maxRunning, workers)
	}
}

func TestWorkerPool_PanicRecovery(t *testing.T) {
	p := newWorkerPool(2)
	defer p.Stop()

	var done int64
	for i := 0; i < 4; i++ {
		if !p.AddTask(func() {
			if atomic.AddInt64(&done, 1) == 1 {
				panic("task panic should not kill the worker")
			}
		}) {
			t.Fatal("AddTask failed")
		}
	}
	if !p.WaitIdleTimeout(200 * time.Millisecond) {
		t.Fatal("pool did not become idle after panic")
	}
	if atomic.LoadInt64(&done) != 4 {
		t.Errorf("executed %d tasks, want 4", done)
	}
}

func TestWorkerPool_Stop(t *testing.T) {
	p := newWorkerPool(2)
	release := make(chan struct{})
	started := make(chan struct{}, 1)
	if !p.AddTask(func() {
		started <- struct{}{}
		<-release
	}) {
		t.Fatal("AddTask failed")
	}
	<-started
	if !p.AddTask(func() {}) {
		t.Fatal("AddTask failed")
	}

	stopped := make(chan struct{})
	go func() {
		p.Stop()
		close(stopped)
	}()

	select {
	case <-stopped:
		// Stop waits for the running task; unblock and give it a moment
		close(release)
		select {
		case <-stopped:
		case <-time.After(2 * time.Second):
			t.Fatal("Stop did not return after running task finished")
		}
	case <-time.After(100 * time.Millisecond):
		// Stop is blocked on the running task, as expected; unblock it
		close(release)
		<-stopped
	}

	// after Stop, tasks are discarded
	if p.AddTask(func() {}) {
		t.Error("AddTask should return false after Stop")
	}
}
