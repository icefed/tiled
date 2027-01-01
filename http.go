package tiled

import (
	"compress/gzip"
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"
)

const (
	// readBufferSize
	readBufferSize = 512 * 1024
)

// ConnectOptions ...
type ConnectOptions struct {
	Proxy ProxyConfig
	// seconds
	ConnectTimeoutSec int

	// seconds
	TimeoutSec int

	// TLS
	TLSInsecureSkipVerify bool
}

func (c *ConnectOptions) Clone() *ConnectOptions {
	if c == nil {
		return nil
	}
	return &ConnectOptions{
		Proxy:                 c.Proxy.Clone(),
		ConnectTimeoutSec:     c.ConnectTimeoutSec,
		TimeoutSec:            c.TimeoutSec,
		TLSInsecureSkipVerify: c.TLSInsecureSkipVerify,
	}
}

type HTTPConfig struct {
	ConnectOptions ConnectOptions
	UserAgent      string
	AutoReferer    bool

	roundTripper http.RoundTripper
}

func (c *HTTPConfig) RoundTrip(req *http.Request) (*http.Response, error) {
	if c.UserAgent != "" {
		if req.Header.Get("User-Agent") == "" {
			req.Header.Set("User-Agent", c.UserAgent)
		}
	}
	if c.AutoReferer {
		if req.Header.Get("Referer") == "" {
			req.Header.Set("Referer", fmt.Sprintf("%s://%s", req.URL.Scheme, req.URL.Host))
		}
	}
	return c.roundTripper.RoundTrip(req)
}

func (c HTTPConfig) Clone() HTTPConfig {
	return HTTPConfig{
		ConnectOptions: c.ConnectOptions,
		UserAgent:      c.UserAgent,
		AutoReferer:    c.AutoReferer,
		roundTripper:   c.roundTripper,
	}
}

func (c *HTTPConfig) buildHTTPClient() *http.Client {
	transport := &http.Transport{
		MaxIdleConns:        100,
		MaxIdleConnsPerHost: 10,
		DisableKeepAlives:   false,
		// DisableCompression will auto delete headers from response and uncompressed data
		// https://golang.org/src/net/http/transport.go?#L1781
		// DisableCompression: true,
	}
	httpClient := &http.Client{
		Transport: transport,
	}
	transport.Proxy = c.ConnectOptions.Proxy.ProxyFunc()
	if c.ConnectOptions.ConnectTimeoutSec > 0 {
		transport.DialContext = (&net.Dialer{
			Timeout: time.Duration(c.ConnectOptions.ConnectTimeoutSec) * time.Second,
		}).DialContext
	}
	if c.ConnectOptions.TimeoutSec > 0 {
		httpClient.Timeout = time.Duration(c.ConnectOptions.TimeoutSec) * time.Second
	}
	if c.ConnectOptions.TLSInsecureSkipVerify {
		if transport.TLSClientConfig == nil {
			transport.TLSClientConfig = &tls.Config{}
		}
		transport.TLSClientConfig.InsecureSkipVerify = c.ConnectOptions.TLSInsecureSkipVerify
	}

	c.roundTripper = transport
	httpClient.Transport = c
	return httpClient
}

// RequestOptions ...
type RequestOptions struct {
	Headers   map[string]string
	BasicAuth *Auth
	UserAgent string
	Referer   string
	Cookies   []*http.Cookie
}

func (o *RequestOptions) Clone() *RequestOptions {
	if o == nil {
		return nil
	}
	co := &RequestOptions{
		Headers:   make(map[string]string, len(o.Headers)),
		BasicAuth: o.BasicAuth.Clone(),
		UserAgent: o.UserAgent,
		Referer:   o.Referer,
		Cookies:   make([]*http.Cookie, len(o.Cookies)),
	}

	for k, v := range o.Headers {
		co.Headers[k] = v
	}
	for i, v := range o.Cookies {
		co.Cookies[i] = v
	}
	return co
}

func MergeRequestOptions(ro1, ro2 *RequestOptions) *RequestOptions {
	if ro1 == nil && ro2 == nil {
		return nil
	}

	if ro1 == nil {
		return ro2
	}
	if ro2 == nil {
		return ro1
	}

	ro := ro1.Clone()
	for k, v := range ro2.Headers {
		ro.Headers[k] = v
	}
	if ro2.BasicAuth != nil {
		ro.BasicAuth = ro2.BasicAuth.Clone()
	}
	if ro2.UserAgent != "" {
		ro.UserAgent = ro2.UserAgent
	}
	if ro2.Referer != "" {
		ro.Referer = ro2.Referer
	}
	for i, v := range ro2.Cookies {
		ro.Cookies[i] = v
	}
	return ro
}

func buildRequest(ctx context.Context, url string, method string, options *RequestOptions) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, url, nil)
	if err != nil {
		return nil, err
	}
	if options == nil {
		return req, nil
	}
	// headers
	for k, v := range options.Headers {
		req.Header.Set(k, v)
	}
	req.Header.Set("Accept-Encoding", "gzip")

	// BasicAuth
	if options.BasicAuth != nil {
		req.SetBasicAuth(options.BasicAuth.Username, options.BasicAuth.Password)
	}
	// UserAgent
	if options.UserAgent != "" {
		req.Header.Set("User-Agent", options.UserAgent)
	}
	// Referer
	if options.Referer != "" {
		req.Header.Set("Referer", options.Referer)
	}
	// Cookie
	for _, cookie := range options.Cookies {
		if cookie == nil {
			continue
		}
		req.AddCookie(cookie)
	}
	return req, nil
}

type URLResource struct {
	// redirect
	redirectURL   string
	redirectRefer string

	filename    string
	length      int64
	acceptRange bool
}

func preCheckURLResource(ctx context.Context, httpClient *http.Client, url string, options *RequestOptions) (*URLResource, error) {
	resource, err := preCheckURLResourceHeadMethod(ctx, httpClient, url, options)
	// first request may not return Content-Length
	if err != nil || resource.length == 0 {
		// try GET method
		resource, err = preCheckURLResourceGetMethod(ctx, httpClient, url, options)
		// first request may return Content-Range:[bytes 0-0/*]
		if err == nil && resource.length == 0 {
			resource, err = preCheckURLResourceGetMethod(ctx, httpClient, url, options)
		}
	}
	return resource, err
}

func preCheckURLResourceHeadMethod(ctx context.Context, httpClient *http.Client, url string, options *RequestOptions) (*URLResource, error) {
	req, err := buildRequest(ctx, url, "HEAD", options)
	if err != nil {
		return nil, err
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	resource := &URLResource{}

	// check redirect
	lastReqURL := resp.Request.URL.String()
	if lastReqURL != url {
		resource.redirectURL = lastReqURL
		resource.redirectRefer = resp.Request.Referer()
	}
	// if HEAD method not support by server
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status code: %d", resp.StatusCode)
	}

	resource.filename = getFilenameFromContentDisposition(resp)
	contentLength := resp.Header.Get("Content-Length")
	resource.length, _ = strconv.ParseInt(contentLength, 10, 64)
	// https://developer.mozilla.org/en-US/docs/Web/HTTP/Headers/Accept-Ranges
	if resp.Header.Get("Accept-Ranges") == "bytes" && resource.length > 0 {
		resource.acceptRange = true
	}
	return resource, nil
}

func preCheckURLResourceGetMethod(ctx context.Context, httpClient *http.Client, url string, options *RequestOptions) (*URLResource, error) {
	req, err := buildRequest(ctx, url, "GET", options)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Range", "bytes=0-0")
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	resource := &URLResource{}

	// check redirect
	lastReqURL := resp.Request.URL.String()
	if lastReqURL != url {
		resource.redirectURL = lastReqURL
		resource.redirectRefer = resp.Request.Referer()
	}

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		return nil, fmt.Errorf("error: http status %d", resp.StatusCode)
	}
	resource.filename = getFilenameFromContentDisposition(resp)
	resource.length, _ = readLengthFromContentRange(resp.Header.Get("Content-Range"))

	if resp.Header.Get("Accept-Ranges") == "bytes" && resource.length > 0 {
		resource.acceptRange = true
	}
	return resource, nil
}

func readLengthFromContentRange(contentRange string) (int64, error) {
	if contentRange == "" {
		return 0, nil
	}
	pairs := strings.Split(contentRange, "/")
	if len(pairs) < 2 {
		return 0, nil
	}
	return strconv.ParseInt(pairs[1], 10, 64)
}

// getFilenameFromContentDisposition get filename from response header Content-Disposition
// https://developer.mozilla.org/en-US/docs/Web/HTTP/Headers/Content-Disposition
func getFilenameFromContentDisposition(resp *http.Response) (filename string) {
	contentDisposition := resp.Header.Get("Content-Disposition") // attachment; filename="test.txt"
	if contentDisposition != "" {
		pairs := strings.Split(contentDisposition, ";")
		for _, pair := range pairs {
			trimSpace := strings.TrimSpace(pair)
			if strings.HasPrefix(trimSpace, "filename") {
				return path.Base(strings.Trim(strings.TrimPrefix(trimSpace, "filename"), "*=\""))
			}
		}
	}

	sourceURL, _ := url.PathUnescape(resp.Request.URL.String())
	index := strings.IndexAny(sourceURL, "?&#")
	if index != -1 {
		sourceURL = sourceURL[:index]
	}
	return path.Base(sourceURL)
}

// doDataRequest do http request and read all data to buff
func doDataRequest(client *http.Client, req *http.Request, w io.WriterAt, offset int64) error {
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	buff := make([]byte, readBufferSize)
	readsize := 0
	writesize := 0
	n := 0
	for {
		n, err = resp.Body.Read(buff[readsize%readBufferSize:])
		readsize += n
		if readsize-writesize == readBufferSize {
			_, e := w.WriteAt(buff, offset+int64(writesize))
			if e != nil {
				return e
			}
			writesize += readBufferSize
		}
		if err != nil {
			if err == io.EOF {
				err = nil
			}
			break
		}
	}
	if readsize-writesize > 0 {
		_, e := w.WriteAt(buff[:readsize-writesize], offset+int64(writesize))
		if e != nil {
			return e
		}
	}
	return err
}

// doChunkRequest do http request and read all data to w
func doChunkRequest(client *http.Client, req *http.Request, w io.Writer) error {
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	// check Content-Encoding header
	encode := resp.Header.Get("Content-Encoding")

	var reader io.Reader
	switch encode {
	case "gzip":
		gr, gerr := gzip.NewReader(resp.Body)
		if gerr != nil {
			return gerr
		}
		defer gr.Close()
		reader = gr
	default:
		reader = resp.Body
	}

	_, err = io.Copy(w, reader)
	if err != nil {
		return err
	}
	return nil
}
