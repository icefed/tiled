package tiled

type taskOptions struct {
	group          string
	saveDir        string
	filename       string
	requestOptions *RequestOptions
}

type TaskOption interface {
	apply(*taskOptions)
}

type taskOptionFunc struct {
	f func(*taskOptions)
}

func (o taskOptionFunc) apply(opts *taskOptions) {
	o.f(opts)
}

// WithGroup sets the group for the task, if not set, the default group will be used
func WithGroup(group string) TaskOption {
	return taskOptionFunc{
		f: func(o *taskOptions) {
			o.group = group
		},
	}
}

// WithFilename specifies the filename the file will be saved for the task
func WithFilename(filename string) TaskOption {
	return taskOptionFunc{
		f: func(o *taskOptions) {
			o.filename = filename
		},
	}
}

// WithRequestOptions overrides and merges the default request options
func WithRequestOptions(options *RequestOptions) TaskOption {
	return taskOptionFunc{
		f: func(o *taskOptions) {
			o.requestOptions = options
		},
	}
}
