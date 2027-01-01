package tiled

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path"
	"slices"
	"sync"
	"time"
)

var (
	ErrGroupNotFound = errors.New("group not found")
	ErrGroupExists   = errors.New("group exists")
	ErrTaskNotFound  = errors.New("task not found")
)

const (
	checkInterval = time.Millisecond * 100

	progressInterval = time.Millisecond * 500

	// retryInterval is the backoff between two attempts of the same task
	retryInterval = time.Second

	// DefaultIdleTimeout for WaitAll
	DefaultIdleTimeout = time.Second * 5
)

type group struct {
	name       string
	httpClient *http.Client

	GroupConfig
}

type Tiled struct {
	mu sync.Mutex
	wg sync.WaitGroup

	workerPool *workerPool
	ctx        context.Context
	ctxCancel  context.CancelFunc

	config          *Config
	groups          map[string]*group
	inQueueTasks    []*task
	pausedTasks     []*task
	finishedTasks   []*task
	errorTasks      []*task
	inProgressTasks map[string]*task
}

// NewTiled create a new Tiled with default config
func NewTiled() *Tiled {
	return newTiled(&defaultConfig)
}

// NewTiledWithConfig create a new Tiled with config
func NewTiledWithConfig(config *Config) *Tiled {
	if config == nil {
		config = &defaultConfig
	} else {
		if config.ConcurrentTasks <= 0 {
			config.ConcurrentTasks = defaultConfig.ConcurrentTasks
		}
		if config.ConnectionsPerTask <= 0 {
			config.ConnectionsPerTask = defaultConnectionsPerTask
		}
		if config.SaveDir == "" {
			config.SaveDir = defaultConfig.SaveDir
		}
		if config.FileConflictAction != ActionRenewName &&
			config.FileConflictAction != ActionOverwrite &&
			config.FileConflictAction != ActionSkip &&
			config.FileConflictAction != ActionSkipSameSize {
			config.FileConflictAction = defaultConfig.FileConflictAction
		}
		if config.ErrorRetryTimes < 0 {
			config.ErrorRetryTimes = defaultConfig.ErrorRetryTimes
		}
		if config.ProgressBar == nil {
			config.ProgressBar = defaultConfig.ProgressBar
		}
	}

	return newTiled(config)
}

func newTiled(config *Config) *Tiled {
	tm := &Tiled{
		workerPool:      newWorkerPool(config.ConcurrentTasks),
		config:          config,
		groups:          make(map[string]*group),
		inQueueTasks:    make([]*task, 0),
		pausedTasks:     make([]*task, 0),
		finishedTasks:   make([]*task, 0),
		inProgressTasks: make(map[string]*task),
	}
	tm.ctx, tm.ctxCancel = context.WithCancel(context.Background())
	// init default group
	tm.groups[""] = &group{
		GroupConfig: GroupConfig{
			SaveDir:            tm.config.SaveDir,
			FileConflictAction: tm.config.FileConflictAction,
			HTTPConfig:         tm.config.HTTPConfig,
		},
		httpClient: tm.config.HTTPConfig.buildHTTPClient(),
	}

	tm.wg.Add(1)
	go tm.run()

	return tm
}

func (tm *Tiled) AddGroup(name string, config *GroupConfig) error {
	tm.mu.Lock()
	defer tm.mu.Unlock()

	_, ok := tm.groups[name]
	if ok {
		return ErrGroupExists
	}
	g := &group{
		name: name,
	}
	tm.groups[name] = g
	if config != nil {
		// TODO: check FileConflictAction
		g.GroupConfig = *config
		if g.SaveDir == "" {
			g.SaveDir = currentDir
		}
	}
	g.httpClient = g.HTTPConfig.buildHTTPClient()
	return nil
}

func (tm *Tiled) RemoveGroup(name string) {
	if name == "" {
		return
	}

	tm.mu.Lock()
	defer tm.mu.Unlock()

	delete(tm.groups, name)
}

func (tm *Tiled) ListGroups() []string {
	tm.mu.Lock()
	defer tm.mu.Unlock()

	keys := make([]string, 0, len(tm.groups))
	for k := range tm.groups {
		keys = append(keys, k)
	}
	return keys
}

// type Task struct {
// 	Name     string
// 	Length   int64
// 	Status   int
// 	Progress int // 100.00%
// 	// bytes download per second
// 	// Speed int
// }

// func (tm *TaskManager) ListTasks(mask int) []Task {
// 	tasks := make([]Task, 0)
// 	for _, task := range tm.tasks {
// 		if mask&task.status.Status != 0 {
// 			tasks = append(tasks, task)
// 		}
// 	}
// 	return tasks
// }

// TaskID returns the task id for a URL. The id is the hex encoded SHA256 of
// the URL and is used by PauseTask/ResumeTask/DeleteTask and Tasks.
func TaskID(url string) string {
	return hex.EncodeToString(NewSHA256([]byte(url)))
}

func (tm *Tiled) exist(url string) bool {
	if len(url) == 0 {
		return false
	}
	if slices.ContainsFunc(tm.inQueueTasks, func(t *task) bool {
		return t.url == url
	}) {
		return true
	}
	if slices.ContainsFunc(tm.pausedTasks, func(t *task) bool {
		return t.url == url
	}) {
		return true
	}
	if slices.ContainsFunc(tm.finishedTasks, func(t *task) bool {
		return t.url == url
	}) {
		return true
	}
	for _, t := range tm.inProgressTasks {
		if t.url == url {
			return true
		}
	}

	return false
}

func (tm *Tiled) AddTask(url string, options ...TaskOption) error {
	if len(url) == 0 {
		return nil
	}
	tm.mu.Lock()
	defer tm.mu.Unlock()

	if tm.exist(url) {
		return nil
	}

	id := TaskID(url)
	var opts *taskOptions
	groupName := ""
	if len(options) > 0 {
		opts = &taskOptions{}
		for _, option := range options {
			option.apply(opts)
		}
		groupName = opts.group
	}
	group, ok := tm.groups[groupName]
	if !ok {
		return ErrGroupNotFound
	}
	t := &task{
		id:    id,
		group: group,
		url:   url,
		opts:  opts,
	}
	tm.inQueueTasks = append(tm.inQueueTasks, t)

	return nil
}

func (tm *Tiled) run() {
	defer tm.wg.Done()
	checkTicker := time.NewTicker(checkInterval)
	defer checkTicker.Stop()
	progressTicker := time.NewTicker(progressInterval)
	defer progressTicker.Stop()
	for {
		select {
		case <-tm.ctx.Done():
			return
		case <-checkTicker.C:
			tm.mu.Lock()
			tm.reapTasks()
			tm.dispatchTasks()
			tm.mu.Unlock()
		case <-progressTicker.C:
			if *tm.config.ProgressBar {
				tm.mu.Lock()
				tm.printTasksProgress()
				tm.mu.Unlock()
			}
		}
	}
}

// reapTasks moves terminal tasks out of inProgressTasks so their concurrency
// slots are freed. Finished tasks go to finishedTasks; stopped tasks go to
// errorTasks if they carry an error, otherwise to finishedTasks; paused tasks
// go to pausedTasks.
func (tm *Tiled) reapTasks() {
	for id, t := range tm.inProgressTasks {
		st := t.Status()
		if st != TaskStatusFinished && st != TaskStatusStopped && st != TaskStatusPaused {
			continue
		}
		delete(tm.inProgressTasks, id)
		index := slices.IndexFunc(tm.errorTasks, func(v *task) bool {
			return v.id == id
		})
		switch st {
		case TaskStatusFinished:
			if index >= 0 {
				tm.errorTasks = slices.Delete(tm.errorTasks, index, index+1)
			}
			tm.finishedTasks = append(tm.finishedTasks, t)
		case TaskStatusPaused:
			if t.isResumeRequested() {
				t.clearPause()
				t.setStatus(TaskStatusWaiting)
				tm.inQueueTasks = append(tm.inQueueTasks, t)
			} else {
				tm.pausedTasks = append(tm.pausedTasks, t)
			}
		default:
			if t.getErr() != nil {
				if index < 0 {
					tm.errorTasks = append(tm.errorTasks, t)
				}
			} else {
				if index >= 0 {
					tm.errorTasks = slices.Delete(tm.errorTasks, index, index+1)
				}
				tm.finishedTasks = append(tm.finishedTasks, t)
			}
		}
	}
}

// dispatchTasks submits queued tasks to the worker pool while concurrency
// slots are available.
func (tm *Tiled) dispatchTasks() {
	for len(tm.inProgressTasks) < tm.config.ConcurrentTasks && len(tm.inQueueTasks) > 0 {
		t := tm.inQueueTasks[0]
		tm.inQueueTasks = tm.inQueueTasks[1:]
		t.connections = tm.config.ConnectionsPerTask
		tm.inProgressTasks[t.id] = t
		tm.workerPool.AddTask(func() {
			tm.runTask(t)
		})
	}
}

// runTask executes a task with retries. It runs on a worker pool goroutine.
func (tm *Tiled) runTask(t *task) {
	retries := 0
	for {
		t.Start(tm.ctx)
		if t.Status() != TaskStatusError {
			return
		}

		tm.mu.Lock()
		if t.isDeleted() {
			tm.mu.Unlock()
			return
		}
		if index := slices.IndexFunc(tm.errorTasks, func(v *task) bool {
			return t.id == v.id
		}); index < 0 {
			tm.errorTasks = append(tm.errorTasks, t)
		}
		tm.mu.Unlock()

		if tm.ctx.Err() != nil {
			return
		}
		// ErrorRetryTimes 0 means unlimited retries
		if tm.config.ErrorRetryTimes > 0 && retries >= tm.config.ErrorRetryTimes {
			// retries exhausted: mark as terminal so the slot is freed
			t.setStatus(TaskStatusStopped)
			return
		}
		retries++
		select {
		case <-tm.ctx.Done():
			return
		case <-time.After(retryInterval):
		}
	}
}

func (tm *Tiled) printTasksProgress() {
	buf := bytes.NewBuffer(nil)
	buf.WriteString(fmt.Sprintf("Waiting: %d    Paused: %d    Downloading: %d    Finished/Stopped: %d    Errors: %d",
		len(tm.inQueueTasks), len(tm.pausedTasks), len(tm.inProgressTasks), len(tm.finishedTasks), len(tm.errorTasks)))
	for _, task := range tm.errorTasks {
		buf.WriteString("\n")
		buf.WriteString(fmt.Sprintf("%s Error: %v", task.GetFilename(), task.getErr()))
	}
	var tasksStat []TaskStat
	for _, task := range tm.inProgressTasks {
		if task.Status() != TaskStatusRunning {
			continue
		}
		tasksStat = append(tasksStat, task.Stat())
	}
	slices.SortFunc(tasksStat, func(a, b TaskStat) int {
		return int(a.StartTime.Sub(b.StartTime))
	})

	for _, taskStat := range tasksStat {
		buf.WriteString("\n")
		buf.WriteString(fmt.Sprintf("[%3d%%/%4s] %s/s ETA: %s %s", taskStat.Progress,
			FormatSize(taskStat.Length), FormatSpeed(int64(taskStat.Speed)), taskStat.ETA, taskStat.Name))
	}

	printProgress(buf.String())
}

func (tm *Tiled) allTasksFinished() bool {
	tm.mu.Lock()
	defer tm.mu.Unlock()

	return len(tm.inQueueTasks) == 0 && len(tm.inProgressTasks) == 0
}

func (tm *Tiled) groupTasksFinished(group string) bool {
	tm.mu.Lock()
	defer tm.mu.Unlock()

	if len(tm.inQueueTasks) == 0 && len(tm.inProgressTasks) == 0 {
		return true
	}
	count := 0
	for _, t := range tm.inProgressTasks {
		if t.group.name == group {
			count++
		}
	}
	for _, t := range tm.inQueueTasks {
		if t.group.name == group {
			count++
		}
	}
	if count == 0 {
		return true
	}
	return false
}

// WaitAll wait for all tasks to finish
func (tm *Tiled) WaitAll() {
	tm.waitIdleTimeout(tm.allTasksFinished, DefaultIdleTimeout)
	tm.workerPool.WaitIdleTimeout(DefaultIdleTimeout)
}

// WaitAllWithIdleTimeout wait for all tasks to finish with idle timeout
func (tm *Tiled) WaitAllWithIdleTimeout(idleTimeout time.Duration) {
	tm.waitIdleTimeout(tm.allTasksFinished, idleTimeout)
	tm.workerPool.WaitIdleTimeout(idleTimeout)
}

// WaitGroup wait for tasks in group to finish with idle timeout
func (tm *Tiled) WaitGroup(group string, idleTimeout time.Duration) {
	isIdle := func() bool { return tm.groupTasksFinished(group) }
	tm.waitIdleTimeout(isIdle, idleTimeout)
}

// Tasks returns a snapshot of all tasks currently known to the manager,
// including waiting, paused, running, finished and errored tasks.
func (tm *Tiled) Tasks() []TaskStat {
	tm.mu.Lock()
	defer tm.mu.Unlock()

	tasks := make([]TaskStat, 0, len(tm.inQueueTasks)+len(tm.pausedTasks)+len(tm.inProgressTasks)+len(tm.finishedTasks)+len(tm.errorTasks))
	for _, t := range tm.inQueueTasks {
		tasks = append(tasks, TaskStat{
			ID:     t.id,
			Name:   t.GetFilename(),
			Status: TaskStatusWaiting,
		})
	}
	for _, t := range tm.pausedTasks {
		tasks = append(tasks, TaskStat{
			ID:       t.id,
			Name:     t.GetFilename(),
			Length:   t.statLength(),
			Status:   TaskStatusPaused,
			Progress: t.statProgress(),
		})
	}
	for _, t := range tm.inProgressTasks {
		tasks = append(tasks, t.Stat())
	}
	for _, t := range tm.finishedTasks {
		tasks = append(tasks, TaskStat{
			ID:       t.id,
			Name:     t.GetFilename(),
			Length:   t.statLength(),
			Status:   t.Status(),
			Progress: 100,
		})
	}
	for _, t := range tm.errorTasks {
		stat := t.Stat()
		tasks = append(tasks, stat)
	}
	return tasks
}

// PauseTask pauses a waiting or running task. A running task finishes its
// current block, persists its download state and moves to the paused list.
// Paused tasks can be resumed with ResumeTask.
func (tm *Tiled) PauseTask(id string) error {
	tm.mu.Lock()
	defer tm.mu.Unlock()

	// waiting task: move to the paused list directly
	if index := slices.IndexFunc(tm.inQueueTasks, func(t *task) bool {
		return t.id == id
	}); index >= 0 {
		t := tm.inQueueTasks[index]
		tm.inQueueTasks = slices.Delete(tm.inQueueTasks, index, index+1)
		t.setStatus(TaskStatusPaused)
		tm.pausedTasks = append(tm.pausedTasks, t)
		return nil
	}

	// running task: cancel the download; the worker persists the state and
	// reapTasks moves it to the paused list
	if t, ok := tm.inProgressTasks[id]; ok {
		t.requestPause()
		return nil
	}

	// already paused
	for _, t := range tm.pausedTasks {
		if t.id == id {
			return nil
		}
	}
	return ErrTaskNotFound
}

// ResumeTask puts a paused task back into the download queue. The download
// continues from the persisted piece state. If the task is still settling
// from PauseTask (it has the paused status but has not been reaped yet), the
// resume is recorded and takes effect on the next scheduler tick.
func (tm *Tiled) ResumeTask(id string) error {
	tm.mu.Lock()
	defer tm.mu.Unlock()

	index := slices.IndexFunc(tm.pausedTasks, func(t *task) bool {
		return t.id == id
	})
	if index >= 0 {
		t := tm.pausedTasks[index]
		tm.pausedTasks = slices.Delete(tm.pausedTasks, index, index+1)
		t.clearPause()
		t.setStatus(TaskStatusWaiting)
		tm.inQueueTasks = append(tm.inQueueTasks, t)
		return nil
	}
	// the task has the paused status but reapTasks has not moved it yet
	if t, ok := tm.inProgressTasks[id]; ok && t.Status() == TaskStatusPaused {
		t.requestResume()
		return nil
	}
	return ErrTaskNotFound
}

// DeleteTask removes a task from the manager. If the task is running it is
// canceled first. When removeFile is true, the partial (or complete) file and
// the persisted state are deleted as well.
func (tm *Tiled) DeleteTask(id string, removeFile bool) error {
	tm.mu.Lock()

	var target *task
	// waiting
	if index := slices.IndexFunc(tm.inQueueTasks, func(t *task) bool {
		return t.id == id
	}); index >= 0 {
		target = tm.inQueueTasks[index]
		tm.inQueueTasks = slices.Delete(tm.inQueueTasks, index, index+1)
	} else if index := slices.IndexFunc(tm.pausedTasks, func(t *task) bool {
		return t.id == id
	}); index >= 0 {
		// paused
		target = tm.pausedTasks[index]
		tm.pausedTasks = slices.Delete(tm.pausedTasks, index, index+1)
	} else if t, ok := tm.inProgressTasks[id]; ok {
		// running: cancel; the worker discards its state on exit
		target = t
		t.requestDelete()
		delete(tm.inProgressTasks, id)
	} else if index := slices.IndexFunc(tm.finishedTasks, func(t *task) bool {
		return t.id == id
	}); index >= 0 {
		// finished
		target = tm.finishedTasks[index]
		tm.finishedTasks = slices.Delete(tm.finishedTasks, index, index+1)
	} else if index := slices.IndexFunc(tm.errorTasks, func(t *task) bool {
		return t.id == id
	}); index >= 0 {
		// errored
		target = tm.errorTasks[index]
		tm.errorTasks = slices.Delete(tm.errorTasks, index, index+1)
	}
	tm.mu.Unlock()

	if target == nil {
		return ErrTaskNotFound
	}
	target.removeState()
	if removeFile {
		if filename := target.GetFilename(); filename != "" {
			_ = os.Remove(path.Join(target.getSaveDir(), filename))
		}
	}
	return nil
}

func (tm *Tiled) waitIdleTimeout(isIdle func() bool, idleTimeout time.Duration) {
	if idleTimeout == 0 {
		idleTimeout = DefaultIdleTimeout
	}
	interval := checkInterval
	finished := false
	for {
		select {
		case <-tm.ctx.Done():
			return
		case <-time.After(interval):
			if isIdle() {
				if finished {
					return
				}
				finished = true
				interval = idleTimeout
			} else if finished {
				finished = false
				interval = checkInterval
			}
		}
	}
}

func (tm *Tiled) Stop() {
	tm.ctxCancel()
	tm.workerPool.Stop()
	tm.wg.Wait()
}

// func (tm *TaskManager) StartTasks(ids []string) {
// 	tm.mu.Lock()
// 	defer tm.mu.Unlock()
//
// 	for i, task := range tm.tasks {
// 		if task.status.Status == StatusStopped {
// 			tm.tasks[i].Status = StatusWaiting
// 		}
// 	}
// 	// signal
// }
// func (tm *TaskManager) StopTasks(ids []string) {
// 	tm.mutex.Lock()
// 	defer tm.mutex.Unlock()
//
// 	// for i, task := range tm.tasks {
// 	// 	if task.Status == StatusStopped {
// 	// 		tm.tasks[i].Status == StatusWaiting
// 	// 	}
// 	// }
// }
//
// func (tm *TaskManager) RemoveTask(ids []string) {
// 	tm.mutex.Lock()
// 	defer tm.mutex.Unlock()
// 	return nil
//
// }
//
// func (tm *TaskManager) StartAll() error {
// 	tm.mutex.Lock()
// 	defer tm.mutex.Unlock()
// 	return nil
// }
//
// func (tm *TaskManager) StopAll() error {
// 	tm.mutex.Lock()
// 	defer tm.mutex.Unlock()
// 	return nil
// }

// Clear will delete all finished tasks
// func (tm *TaskManager) Clear() {
// 	tm.mu.Lock()
// 	defer tm.mu.Unlock()

// for i, task := range tm.tasks {
// 	switch task.status.Status {
// 	case StatusWaiting:
// 	case StatusRunning:
// 	case StatusStopped:
// 	case StatusFinished:
// 		// delete(tm.tasks, id)
// 	}
// }
// signal
// }
