package tiled

import (
	"os"
	"runtime"
)

var currentDir, _ = os.Getwd()

var defaultConfig = func() Config {
	return Config{
		ConcurrentTasks:    runtime.NumCPU() * 2,
		ConnectionsPerTask: defaultConnectionsPerTask,
		SaveDir:            currentDir,
		FileConflictAction: ActionRenewName,
		ProgressBar:        func() *bool { b := true; return &b }(),
	}
}()

// defaultConnectionsPerTask default concurrent connections per task
const defaultConnectionsPerTask = 4

// if file exists, the action for saving
type FileConflictAction string

const (
	// renewname: generate a new filename, ex: test.txt -> test(1).txt
	ActionRenewName FileConflictAction = "renewname"
	// overwrite: overwrite the file
	ActionOverwrite FileConflictAction = "overwrite"
	// skip: skip this task
	ActionSkip FileConflictAction = "skip"
	// skipsamesize: skip this task if file size is the same, otherwise overwrite
	ActionSkipSameSize FileConflictAction = "skipsamesize"
)

// Config tiled config
type Config struct {
	// Concurrent max tasks, default cpu core
	ConcurrentTasks int

	// ConnectionsPerTask max concurrent connections per task when the server
	// supports range requests, default 4
	ConnectionsPerTask int

	// SaveDir for saving files, default use current dir
	SaveDir string

	FileConflictAction FileConflictAction

	// HTTP config
	HTTPConfig HTTPConfig

	// Error retry times, 0 means unlimited
	ErrorRetryTimes int

	// show progress bar
	ProgressBar *bool
}

type GroupConfig struct {
	// SaveDir for saving files, default use current dir
	SaveDir string

	FileConflictAction FileConflictAction

	// HTTP config
	HTTPConfig HTTPConfig

	RequestOptions *RequestOptions
}
