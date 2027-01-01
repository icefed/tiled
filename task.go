package tiled

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path"
	"sync"
	"time"

	"github.com/icefed/tiled/pkg/bitset"
	pkgpath "github.com/icefed/tiled/pkg/path"
)

const (
	// blockSize default 4MB
	blockSize int64 = 4 * 1024 * 1024
	// 512 KB
	defaultBitsetPieceSize = 512 * 1024

	// stateDirName is the sub-directory of SaveDir where task state files
	// (used to resume interrupted downloads) are stored.
	stateDirName = ".tiled"
)

type TaskStatus byte

const (
	TaskStatusNone     = 0x00
	TaskStatusWaiting  = 0x01
	TaskStatusRunning  = 0x02
	TaskStatusError    = 0x04
	TaskStatusStopping = 0x08
	TaskStatusStopped  = 0x10
	TaskStatusFinished = 0x20
	TaskStatusPaused   = 0x40
)

type task struct {
	id    string
	group *group

	// for request
	url  string
	opts *taskOptions

	// max concurrent connections for range download, set on dispatch
	connections int

	resource *URLResource

	file       *os.File
	pieceState *bitset.BitSet

	// mu guards status, err, startTime and resource, which are written by
	// the worker goroutine and read by the scheduler/progress printer.
	mu              sync.Mutex
	pauseRequested  bool
	resumeRequested bool
	deleted         bool
	resumed         bool
	ctx             context.Context
	ctxCancel       context.CancelFunc
	startTime       time.Time
	err             error

	status TaskStatus
}

func (t *task) isPauseRequested() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.pauseRequested
}

func (t *task) clearPause() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.pauseRequested = false
}

// isResumeRequested reports whether ResumeTask was called while the task was
// still settling from a pause; reapTasks then queues it directly.
func (t *task) isResumeRequested() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.resumeRequested
}

func (t *task) requestResume() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.resumeRequested = true
	t.pauseRequested = false
}

func (t *task) isDeleted() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.deleted
}

func (t *task) isResumed() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.resumed
}

func (t *task) setResumed(v bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.resumed = v
}

// requestPause cancels the current download; the worker goroutine will then
// persist the piece state and move the task to the paused list.
func (t *task) requestPause() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.pauseRequested = true
	if t.ctxCancel != nil {
		t.ctxCancel()
	}
}

// requestDelete cancels the current download and marks the task as removed;
// the worker goroutine will discard its state instead of persisting it.
func (t *task) requestDelete() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.deleted = true
	if t.ctxCancel != nil {
		t.ctxCancel()
	}
}

// taskState is the persisted state used to resume an interrupted download.
type taskState struct {
	URL       string `json:"url"`
	Filename  string `json:"filename"`
	Length    int64  `json:"length"`
	PieceSize int    `json:"piece_size"`
	// Pieces is the base64 encoded piece bitset.
	Pieces string `json:"pieces"`
}

func (t *task) Status() TaskStatus {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.status
}

func (t *task) setStatus(s TaskStatus) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.status = s
}

func (t *task) setErr(err error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.err = err
}

func (t *task) getErr() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.err
}

type TaskStat struct {
	ID        string
	StartTime time.Time
	Name      string
	Length    int64
	Status    TaskStatus
	Progress  int // 100%
	Speed     int // bytes download per second
	ETA       time.Duration
	Error     string
}

func (t *task) Stat() TaskStat {
	// collect everything under the lock, compute outside of it — GetFilename
	// locks t.mu too and sync.Mutex is not reentrant
	t.mu.Lock()
	stat := TaskStat{
		ID:        t.id,
		StartTime: t.startTime,
		Status:    t.status,
	}
	optsFilename := ""
	if t.opts != nil {
		optsFilename = t.opts.filename
	}
	resource := t.resource
	pieceState := t.pieceState
	t.mu.Unlock()

	if optsFilename != "" {
		stat.Name = optsFilename
	} else if resource != nil {
		stat.Name = resource.filename
	}
	if resource != nil {
		stat.Length = resource.length
	}
	now := time.Now()
	if pieceState != nil && resource != nil && resource.acceptRange && resource.length > 0 {
		stat.Progress = int(pieceState.Count() * 100 / pieceState.Length())
		spendSeconds := now.Sub(stat.StartTime).Seconds()
		if spendSeconds < 1 {
			spendSeconds = 1
		}
		stat.Speed = int(float64(pieceState.Count()*defaultBitsetPieceSize) / spendSeconds)
		if pieceState.Count() > 0 {
			stat.ETA = time.Duration(int(pieceState.Length()-pieceState.Count())*int(now.Sub(stat.StartTime).Seconds())/int(pieceState.Count())) * time.Second
		}
	}
	return stat
}

func (t *task) getSaveDir() string {
	if t.opts != nil && t.opts.saveDir != "" {
		return t.opts.saveDir
	}
	return t.group.SaveDir
}

func (t *task) getResource() *URLResource {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.resource
}

// statLength returns the expected file length, 0 if unknown.
func (t *task) statLength() int64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.resource != nil {
		return t.resource.length
	}
	return 0
}

// statProgress returns the download progress in percent based on the piece
// state, 0 if unknown.
func (t *task) statProgress() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.pieceState != nil && t.pieceState.Length() > 0 {
		return int(t.pieceState.Count() * 100 / t.pieceState.Length())
	}
	return 0
}

func (t *task) GetFilename() string {
	if t.opts != nil && t.opts.filename != "" {
		return t.opts.filename
	}
	if resource := t.getResource(); resource != nil && resource.filename != "" {
		return resource.filename
	}
	return ""
}

func (t *task) Start(ctx context.Context) {
	err := t.start(ctx)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			// canceled by pause/delete/Stop: persist what we have so the
			// download can be resumed later
			if t.isDeleted() {
				t.removeState()
				t.setStatus(TaskStatusStopped)
				t.setErr(nil)
				return
			}
			t.saveState()
			if t.isPauseRequested() {
				t.setStatus(TaskStatusPaused)
			} else {
				t.setStatus(TaskStatusStopped)
			}
			t.setErr(nil)
			return
		}
		t.setStatus(TaskStatusError)
		t.setErr(err)
	}
}

func (t *task) start(ctx context.Context) error {
	t.ctx, t.ctxCancel = context.WithCancel(ctx)
	if t.isPauseRequested() || t.isDeleted() {
		return context.Canceled
	}
	t.setStatus(TaskStatusRunning)
	t.mu.Lock()
	t.startTime = time.Now()
	t.mu.Unlock()
	// build request
	downURL := t.url
	requestOptions := t.group.RequestOptions
	if t.opts != nil && t.opts.requestOptions != nil {
		requestOptions = MergeRequestOptions(t.group.RequestOptions, t.opts.requestOptions)
	}

	resource, err := preCheckURLResource(t.ctx, t.group.httpClient, downURL, requestOptions)
	if err != nil {
		return err
	}
	t.mu.Lock()
	t.resource = resource
	t.mu.Unlock()

	// try to resume from a persisted state file
	var resumedState *bitset.BitSet
	if resource.acceptRange && resource.length > 0 {
		resumedState = t.loadState(resource)
	}
	t.setResumed(resumedState != nil)

	// open file
	size := resource.length
	if size == 0 {
		size = -1
	}
	err = t.openFile(t.GetFilename(), size)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			t.setStatus(TaskStatusFinished)
			return nil
		}
		return err
	}
	defer t.file.Close()

	t.mu.Lock()
	t.pieceState = bitset.New(calculateStateLength(resource.length, defaultBitsetPieceSize))
	t.mu.Unlock()
	// validateResumeState locks t.mu internally (via GetFilename), so it must
	// run outside the lock above
	if resumedState != nil && t.validateResumeState(resource, resumedState) {
		t.mu.Lock()
		t.pieceState = resumedState
		t.mu.Unlock()
	}

	sw := &stateWriter{
		piecesize: defaultBitsetPieceSize,
		size:      resource.length,
		state:     t.pieceState,
		file:      t.file,
	}

	if resource.acceptRange && resource.length > 0 {
		err = t.rangeDownload(t.ctx, resource.length, requestOptions, sw)
		if err != nil {
			return err
		}
	} else {
		req, err := buildRequest(t.ctx, downURL, http.MethodGet, requestOptions)
		if err != nil {
			return err
		}
		err = doChunkRequest(t.group.httpClient, req, sw)
		if err != nil {
			return err
		}
		if resource.length > 0 && resource.length%int64(defaultBitsetPieceSize) != 0 {
			t.pieceState.Set(resource.length / int64(defaultBitsetPieceSize))
		}
	}
	// download complete: the persisted state is no longer needed
	t.removeState()
	t.setStatus(TaskStatusFinished)

	return nil
}

// statePath returns the path of the state file for the task. The file name is
// derived from the task URL, so it is stable across restarts and independent
// of the remote filename.
func (t *task) statePath() (dir, file string) {
	saveDir := t.getSaveDir()
	dir = path.Join(saveDir, stateDirName)
	name := hex.EncodeToString(NewSHA256([]byte(t.url))) + ".json"
	return dir, path.Join(dir, name)
}

// saveState persists the piece bitset so the download can be resumed later.
// It is a no-op for tasks that cannot be range-resumed.
func (t *task) saveState() {
	t.mu.Lock()
	resource, pieceState := t.resource, t.pieceState
	t.mu.Unlock()
	if resource == nil || pieceState == nil || !resource.acceptRange || resource.length <= 0 {
		return
	}
	dir, p := t.statePath()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	st := taskState{
		URL:       t.url,
		Filename:  resource.filename,
		Length:    resource.length,
		PieceSize: defaultBitsetPieceSize,
		Pieces:    base64.StdEncoding.EncodeToString(pieceState.Data()),
	}
	b, err := json.Marshal(st)
	if err != nil {
		return
	}
	_ = os.WriteFile(p, b, 0o644)
}

// loadState reads and validates the persisted state for the task. It returns
// nil when no valid state exists.
func (t *task) loadState(resource *URLResource) *bitset.BitSet {
	_, p := t.statePath()
	b, err := os.ReadFile(p)
	if err != nil {
		return nil
	}
	var st taskState
	if err := json.Unmarshal(b, &st); err != nil {
		return nil
	}
	if st.URL != t.url || st.Length != resource.length || st.PieceSize != defaultBitsetPieceSize {
		return nil
	}
	raw, err := base64.StdEncoding.DecodeString(st.Pieces)
	if err != nil {
		return nil
	}
	stateLength := calculateStateLength(resource.length, defaultBitsetPieceSize)
	return bitset.NewFromData(stateLength, raw)
}

// removeState deletes the persisted state file, best effort.
func (t *task) removeState() {
	_, p := t.statePath()
	_ = os.Remove(p)
}

// validateResumeState checks that the partial file on disk actually contains
// the data claimed by the piece bitset; otherwise the state is discarded and
// the download starts over.
func (t *task) validateResumeState(resource *URLResource, bs *bitset.BitSet) bool {
	filePath := path.Join(t.getSaveDir(), t.GetFilename())
	st, err := os.Stat(filePath)
	if err != nil {
		return false
	}
	maxSet := bs.MaxSet()
	if maxSet < 0 {
		return true
	}
	required := (maxSet + 1) * int64(defaultBitsetPieceSize)
	if required > resource.length {
		required = resource.length
	}
	return st.Size() >= required
}

func (t *task) Stop() {
	if t.ctxCancel != nil {
		t.ctxCancel()
		t.setStatus(TaskStatusStopping)
	}
}

func (t *task) openFile(filename string, size int64) error {
	var err error
	saveDir := t.getSaveDir()
	if !pkgpath.Exists(saveDir) {
		err = os.MkdirAll(saveDir, 0o755)
		if err != nil {
			return err
		}
	}
	filePath := path.Join(saveDir, filename)
	size, exists := pkgpath.ExistsWithSize(filePath)
	// resumed download: the partial file belongs to this task, open it
	// as-is without truncating or generating a new name
	if t.isResumed() {
		t.file, err = os.OpenFile(filePath, os.O_CREATE|os.O_WRONLY, 0o644)
		return err
	}
	switch t.group.FileConflictAction {
	case ActionRenewName:
		// create exclusively to avoid a race between concurrent tasks
		// picking the same new name
		for {
			t.file, err = os.OpenFile(filePath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
			if err == nil {
				break
			}
			if !errors.Is(err, os.ErrExist) {
				return err
			}
			filePath = path.Join(saveDir, pkgpath.RenewName(saveDir, filename))
		}
	case ActionOverwrite:
		t.file, err = os.OpenFile(filePath, os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			return err
		}
		if exists {
			err = t.file.Truncate(0)
			if err != nil {
				t.file.Close()
				t.file = nil
				return err
			}
		}
	case ActionSkip:
		if exists {
			return os.ErrExist
		}
	case ActionSkipSameSize:
		if exists && size == t.resource.length {
			return os.ErrExist
		}
		t.file, err = os.OpenFile(filePath, os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			return err
		}
		if exists {
			err = t.file.Truncate(0)
			if err != nil {
				t.file.Close()
				t.file = nil
				return err
			}
		}
	}
	return nil
}

// blockAllocator allocates file blocks to download workers. A block may span
// multiple pieces; the piece bitset tracks progress so the same allocator can
// later be used to resume unfinished pieces.
type blockAllocator struct {
	mu       sync.Mutex
	bs       *bitset.BitSet
	inflight map[int64]struct{}
	cursor   int64
	length   int64
}

func newBlockAllocator(bs *bitset.BitSet, length int64) *blockAllocator {
	return &blockAllocator{
		bs:       bs,
		inflight: make(map[int64]struct{}),
		length:   length,
	}
}

// next returns the next not-finished and not-in-flight block. ok is false when
// all blocks are finished or being downloaded.
func (a *blockAllocator) next() (start, end, piece int64, ok bool) {
	total := a.bs.Length()
	if total == 0 {
		return 0, 0, 0, false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for i := int64(0); i < total; i++ {
		p := (a.cursor + i) % total
		if a.bs.Test(p) {
			continue
		}
		if _, busy := a.inflight[p]; busy {
			continue
		}
		a.inflight[p] = struct{}{}
		a.cursor = (p + 1) % total
		start = p * int64(defaultBitsetPieceSize)
		end = start + blockSize - 1
		if end >= a.length {
			end = a.length - 1
		}
		return start, end, p, true
	}
	return 0, 0, 0, false
}

// finish marks a block as downloaded.
func (a *blockAllocator) finish(piece int64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.inflight, piece)
	a.bs.Set(piece)
}

// release gives back an unfinished block, e.g. when a worker fails.
func (a *blockAllocator) release(piece int64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.inflight, piece)
}

func (t *task) rangeDownload(ctx context.Context, length int64, requestOptions *RequestOptions, sw *stateWriter) error {
	connections := t.connections
	if connections < 1 {
		connections = defaultConnectionsPerTask
	}
	if int64(connections) > calculateStateLength(length, defaultBitsetPieceSize) {
		connections = int(calculateStateLength(length, defaultBitsetPieceSize))
	}

	// the derived context cancels sibling workers as soon as one of them fails
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	alloc := newBlockAllocator(t.pieceState, length)
	errCh := make(chan error, connections)
	var wg sync.WaitGroup
	for i := 0; i < connections; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			t.downloadWorker(ctx, alloc, requestOptions, sw, errCh)
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		if err != nil {
			return err
		}
	}
	// a worker may have exited cleanly right after the context was canceled
	// (between two blocks); never report a partial download as finished
	if err := ctx.Err(); err != nil {
		return err
	}
	return nil
}

func (t *task) downloadWorker(ctx context.Context, alloc *blockAllocator, requestOptions *RequestOptions, sw *stateWriter, errCh chan<- error) {
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		start, end, piece, ok := alloc.next()
		if !ok {
			return
		}

		req, err := buildRequest(ctx, t.url, http.MethodGet, requestOptions)
		if err != nil {
			errCh <- err
			return
		}
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, end))
		err = doDataRequest(t.group.httpClient, req, sw, start)
		if err != nil {
			alloc.release(piece)
			errCh <- err
			return
		}
		alloc.finish(piece)
		// persist progress after every finished block so a crash or pause
		// loses at most one block of work
		t.saveState()
	}
}

func calculateStateLength(length int64, pieceSize int) int64 {
	stateLength := length / int64(pieceSize)
	if length%int64(pieceSize) != 0 {
		stateLength++
	}
	return stateLength
}
