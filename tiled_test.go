package tiled

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// newTestServer serves size bytes with range request support.
func newTestServer(t *testing.T, size int64) (*httptest.Server, string) {
	payload := make([]byte, size)
	for i := range payload {
		payload[i] = byte('A' + i%26)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/file", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Accept-Ranges", "bytes")
		w.Header().Set("Content-Disposition", `attachment; filename="testfile.bin"`)

		rangeHeader := r.Header.Get("Range")
		if rangeHeader == "" {
			w.Header().Set("Content-Length", fmt.Sprintf("%d", size))
			w.Write(payload)
			return
		}
		var start, end int64
		if _, err := fmt.Sscanf(rangeHeader, "bytes=%d-%d", &start, &end); err != nil {
			http.Error(w, "bad range", http.StatusRequestedRangeNotSatisfiable)
			return
		}
		if start < 0 || end >= size || start > end {
			http.Error(w, "bad range", http.StatusRequestedRangeNotSatisfiable)
			return
		}
		w.Header().Set("Content-Length", fmt.Sprintf("%d", end-start+1))
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, size))
		w.WriteHeader(http.StatusPartialContent)
		w.Write(payload[start : end+1])
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, string(payload)
}

func disableProgress() *bool {
	b := false
	return &b
}

func TestTiled_DownloadSingleStream(t *testing.T) {
	srv, payload := newTestServer(t, 1024)

	saveDir := t.TempDir()
	tm := NewTiledWithConfig(&Config{
		ConcurrentTasks:    1,
		ConnectionsPerTask: 1,
		SaveDir:            saveDir,
		ProgressBar:        disableProgress(),
	})
	defer tm.Stop()

	if err := tm.AddTask(srv.URL + "/file"); err != nil {
		t.Fatal(err)
	}
	tm.WaitAllWithIdleTimeout(200 * time.Millisecond)

	want := filepath.Join(saveDir, "testfile.bin")
	got, err := os.ReadFile(want)
	if err != nil {
		t.Fatalf("file not saved: %v", err)
	}
	if string(got) != payload {
		t.Errorf("downloaded content mismatch: len(got)=%d len(want)=%d", len(got), len(payload))
	}
}

func TestTiled_DownloadMultiConnection(t *testing.T) {
	var rangeRequests int64
	srv, payload := newTestServer(t, 512*1024+77) // not piece aligned
	orig := srv.Config.Handler
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Range") != "" {
			atomic.AddInt64(&rangeRequests, 1)
		}
		orig.ServeHTTP(w, r)
	})

	saveDir := t.TempDir()
	tm := NewTiledWithConfig(&Config{
		ConcurrentTasks:    1,
		ConnectionsPerTask: 4,
		SaveDir:            saveDir,
		ProgressBar:        disableProgress(),
	})
	defer tm.Stop()

	if err := tm.AddTask(srv.URL + "/file"); err != nil {
		t.Fatal(err)
	}
	tm.WaitAll()

	if atomic.LoadInt64(&rangeRequests) < 2 {
		t.Errorf("expected multiple range requests, got %d", rangeRequests)
	}

	want := filepath.Join(saveDir, "testfile.bin")
	got, err := os.ReadFile(want)
	if err != nil {
		t.Fatalf("file not saved: %v", err)
	}
	if string(got) != payload {
		t.Errorf("downloaded content mismatch: len(got)=%d len(want)=%d", len(got), len(payload))
	}
}

func TestTiled_MultipleTasks(t *testing.T) {
	srv, payload := newTestServer(t, 3*512*1024)
	_ = srv

	saveDir := t.TempDir()
	tm := NewTiledWithConfig(&Config{
		ConcurrentTasks:    2,
		ConnectionsPerTask: 2,
		SaveDir:            saveDir,
		ProgressBar:        disableProgress(),
	})
	defer tm.Stop()

	for i := 0; i < 5; i++ {
		if err := tm.AddTask(srv.URL + fmt.Sprintf("/file?id=%d", i)); err != nil {
			t.Fatal(err)
		}
	}
	// duplicate URLs are ignored by AddTask
	if err := tm.AddTask(srv.URL + "/file?id=0"); err != nil {
		t.Fatal(err)
	}
	tm.WaitAllWithIdleTimeout(200 * time.Millisecond)

	// all 5 tasks share the same filename; ActionRenewName generates
	// testfile(1..n).bin for the duplicates
	entries, err := os.ReadDir(saveDir)
	if err != nil {
		t.Fatal(err)
	}
	var files []os.DirEntry
	for _, e := range entries {
		if !e.IsDir() { // skip the .tiled state directory
			files = append(files, e)
		}
	}
	if len(files) != 5 {
		t.Errorf("saved %d files, want 5", len(files))
	}
	for _, e := range files {
		data, err := os.ReadFile(filepath.Join(saveDir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if string(data) != payload {
			t.Errorf("file %s content mismatch", e.Name())
		}
		if !strings.HasPrefix(e.Name(), "testfile") {
			t.Errorf("unexpected filename %s", e.Name())
		}
	}
}

// newThrottledTestServer serves size bytes with range request support and
// delays every range (GET) request, so tests can pause mid-download.
func newThrottledTestServer(t *testing.T, size int64, delay time.Duration) (*httptest.Server, string, string) {
	payload := make([]byte, size)
	for i := range payload {
		payload[i] = byte('A' + i%26)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/slow", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Accept-Ranges", "bytes")
		w.Header().Set("Content-Disposition", `attachment; filename="slowfile.bin"`)

		rangeHeader := r.Header.Get("Range")
		if rangeHeader == "" {
			w.Header().Set("Content-Length", fmt.Sprintf("%d", size))
			w.Write(payload)
			return
		}
		time.Sleep(delay)
		var start, end int64
		if _, err := fmt.Sscanf(rangeHeader, "bytes=%d-%d", &start, &end); err != nil {
			http.Error(w, "bad range", http.StatusRequestedRangeNotSatisfiable)
			return
		}
		if start < 0 || end >= size || start > end {
			http.Error(w, "bad range", http.StatusRequestedRangeNotSatisfiable)
			return
		}
		w.Header().Set("Content-Length", fmt.Sprintf("%d", end-start+1))
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, size))
		w.WriteHeader(http.StatusPartialContent)
		w.Write(payload[start : end+1])
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, string(payload), srv.URL + "/slow"
}

// waitTaskStat polls Tasks until the task reaches the wanted status.
func waitTaskStat(t *testing.T, tm *Tiled, id string, status TaskStatus, timeout time.Duration) TaskStat {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		for _, s := range tm.Tasks() {
			if s.ID == id && s.Status == status {
				return s
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("task %s did not reach status %d within %s, last: %+v", id, status, timeout, tm.Tasks())
	return TaskStat{}
}

func TestTiled_PauseResumeTask(t *testing.T) {
	// 9MB = 3 x 4MB blocks; each range request is delayed so we can pause
	// between blocks
	srv, payload, taskURL := newThrottledTestServer(t, 9*1024*1024, 200*time.Millisecond)
	_ = srv

	saveDir := t.TempDir()
	tm := NewTiledWithConfig(&Config{
		ConcurrentTasks:    1,
		ConnectionsPerTask: 1,
		SaveDir:            saveDir,
		ProgressBar:        disableProgress(),
	})
	defer tm.Stop()

	if err := tm.AddTask(taskURL); err != nil {
		t.Fatal(err)
	}
	id := TaskID(taskURL)

	// wait until at least one block has been downloaded
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if stat := tm.findStat(id); stat != nil && stat.Progress > 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	// pause while downloading
	if err := tm.PauseTask(id); err != nil {
		t.Fatal(err)
	}
	waitTaskStat(t, tm, id, TaskStatusPaused, 10*time.Second)

	// the persisted state must exist and the partial file must be there
	stateFile := filepath.Join(saveDir, ".tiled", id+".json")
	if _, err := os.Stat(stateFile); err != nil {
		t.Fatalf("state file missing after pause: %v", err)
	}
	partial := filepath.Join(saveDir, "slowfile.bin")
	if _, err := os.Stat(partial); err != nil {
		t.Fatalf("partial file missing after pause: %v", err)
	}

	// resume and wait for completion
	if err := tm.ResumeTask(id); err != nil {
		t.Fatal(err)
	}
	waitTaskStat(t, tm, id, TaskStatusFinished, 20*time.Second)

	got, err := os.ReadFile(partial)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != payload {
		t.Errorf("downloaded content mismatch: len(got)=%d len(want)=%d", len(got), len(payload))
	}
	// the state file is removed once the task finishes
	if _, err := os.Stat(stateFile); !os.IsNotExist(err) {
		t.Errorf("state file should be removed after finish, err=%v", err)
	}
}

// findStat returns the TaskStat with the given id, or nil.
func (tm *Tiled) findStat(id string) *TaskStat {
	for _, s := range tm.Tasks() {
		if s.ID == id {
			return &s
		}
	}
	return nil
}

func TestTiled_ResumeAfterRestart(t *testing.T) {
	srv, payload, taskURL := newThrottledTestServer(t, 9*1024*1024, 200*time.Millisecond)
	_ = srv

	saveDir := t.TempDir()
	tm := NewTiledWithConfig(&Config{
		ConcurrentTasks:    1,
		ConnectionsPerTask: 1,
		SaveDir:            saveDir,
		ProgressBar:        disableProgress(),
	})

	if err := tm.AddTask(taskURL); err != nil {
		t.Fatal(err)
	}
	id := TaskID(taskURL)

	// wait for some progress, then pause and stop the manager (simulating a
	// process restart)
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if stat := tm.findStat(id); stat != nil && stat.Progress > 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := tm.PauseTask(id); err != nil {
		t.Fatal(err)
	}
	waitTaskStat(t, tm, id, TaskStatusPaused, 10*time.Second)
	tm.Stop()

	stateFile := filepath.Join(saveDir, ".tiled", id+".json")
	if _, err := os.Stat(stateFile); err != nil {
		t.Fatalf("state file missing after restart: %v", err)
	}

	// new manager instance, same saveDir: adding the same URL resumes the
	// partial download instead of starting over
	tm2 := NewTiledWithConfig(&Config{
		ConcurrentTasks:    1,
		ConnectionsPerTask: 1,
		SaveDir:            saveDir,
		ProgressBar:        disableProgress(),
	})
	defer tm2.Stop()
	if err := tm2.AddTask(taskURL); err != nil {
		t.Fatal(err)
	}
	tm2.WaitAllWithIdleTimeout(500 * time.Millisecond)

	got, err := os.ReadFile(filepath.Join(saveDir, "slowfile.bin"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != payload {
		t.Errorf("downloaded content mismatch: len(got)=%d len(want)=%d", len(got), len(payload))
	}
	if _, err := os.Stat(stateFile); !os.IsNotExist(err) {
		t.Errorf("state file should be removed after finish, err=%v", err)
	}
}

func TestTiled_DeleteTask(t *testing.T) {
	srv, payload, taskURL := newThrottledTestServer(t, 9*1024*1024, 200*time.Millisecond)
	_ = srv

	saveDir := t.TempDir()
	tm := NewTiledWithConfig(&Config{
		ConcurrentTasks:    1,
		ConnectionsPerTask: 1,
		SaveDir:            saveDir,
		ProgressBar:        disableProgress(),
	})
	defer tm.Stop()

	id := TaskID(taskURL)

	// delete a waiting task
	if err := tm.AddTask(taskURL); err != nil {
		t.Fatal(err)
	}
	if err := tm.DeleteTask(id, false); err != nil {
		t.Fatal(err)
	}
	if err := tm.DeleteTask(id, false); err == nil {
		t.Error("deleting an unknown task should fail")
	}
	if stat := tm.findStat(id); stat != nil {
		t.Errorf("task still listed after delete: %+v", stat)
	}

	// delete a running task together with its partial file
	if err := tm.AddTask(taskURL); err != nil {
		t.Fatal(err)
	}
	waitTaskStat(t, tm, id, TaskStatusRunning, 10*time.Second)
	if err := tm.DeleteTask(id, true); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if tm.findStat(id) == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if stat := tm.findStat(id); stat != nil {
		t.Errorf("task still listed after delete: %+v", stat)
	}
	if _, err := os.Stat(filepath.Join(saveDir, "slowfile.bin")); !os.IsNotExist(err) {
		t.Errorf("partial file should be removed, err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(saveDir, ".tiled", id+".json")); !os.IsNotExist(err) {
		t.Errorf("state file should be removed, err=%v", err)
	}
	_ = payload
}

func TestTiled_TaskErrorRetries(t *testing.T) {
	_, payload := newTestServer(t, 512*1024)

	var requests int64
	mux := http.NewServeMux()
	mux.HandleFunc("/fail", func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt64(&requests, 1) <= 2 {
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Accept-Ranges", "bytes")
		w.Header().Set("Content-Length", fmt.Sprintf("%d", len(payload)))
		w.Write([]byte(payload))
	})
	failSrv := httptest.NewServer(mux)
	defer failSrv.Close()

	saveDir := t.TempDir()
	tm := NewTiledWithConfig(&Config{
		ConcurrentTasks:    1,
		ConnectionsPerTask: 1,
		SaveDir:            saveDir,
		ErrorRetryTimes:    3,
		ProgressBar:        disableProgress(),
	})
	defer tm.Stop()

	if err := tm.AddTask(failSrv.URL + "/fail"); err != nil {
		t.Fatal(err)
	}
	tm.WaitAllWithIdleTimeout(200 * time.Millisecond)

	if atomic.LoadInt64(&requests) < 3 {
		t.Errorf("expected retries, got %d requests", requests)
	}
	got, err := os.ReadFile(filepath.Join(saveDir, "fail"))
	if err != nil {
		t.Fatalf("file not saved: %v", err)
	}
	if string(got) != payload {
		t.Errorf("downloaded content mismatch")
	}
}
