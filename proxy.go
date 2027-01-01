package tiled

import (
	"net/http"
	"net/url"
	"os"

	"golang.org/x/net/http/httpproxy"
)

// Auth config
type Auth struct {
	Username string
	Password string
}

func (c *Auth) Clone() *Auth {
	if c == nil {
		return nil
	}
	return &Auth{
		Username: c.Username,
		Password: c.Password,
	}
}

// ProxyConfig ...
type ProxyConfig struct {
	Auth *Auth

	// http, https, socks5
	Scheme string

	// host:port
	Address string
}

func (c ProxyConfig) Clone() ProxyConfig {
	return ProxyConfig{
		Auth:    c.Auth.Clone(),
		Scheme:  c.Scheme,
		Address: c.Address,
	}
}

func (c *ProxyConfig) generateURL() string {
	if c == nil {
		return ""
	}
	if c.Address == "" {
		return ""
	}
	if c.Scheme == "" {
		c.Scheme = "http"
	}
	proxyURL := c.Scheme + "://"
	if c.Auth != nil && c.Auth.Username != "" {
		proxyURL = proxyURL + c.Auth.Username + ":" + c.Auth.Password + "@"
	}
	proxyURL = proxyURL + c.Address
	return proxyURL
}

func (c *ProxyConfig) ProxyFunc() func(req *http.Request) (*url.URL, error) {
	proxyConfig := *envProxyConfig
	proxyURL := c.generateURL()
	if proxyURL == "" {
		return func(req *http.Request) (*url.URL, error) {
			return envProxyFunc(req.URL)
		}
	}

	if proxyConfig.HTTPProxy == "" {
		proxyConfig.HTTPProxy = proxyURL
	}
	if proxyConfig.HTTPSProxy == "" {
		proxyConfig.HTTPSProxy = proxyURL
	}
	return func(req *http.Request) (*url.URL, error) {
		return proxyConfig.ProxyFunc()(req.URL)
	}
}

// envProxyConfig get proxy config from environment
var (
	envProxyConfig *httpproxy.Config
	envProxyFunc   func(*url.URL) (*url.URL, error)
)

func init() {
	initProxy()
}

func initProxy() {
	envProxyConfig = httpproxy.FromEnvironment()
	// golang.org/x/net/http/httpproxy not support all_proxy env
	if val := os.Getenv("all_proxy"); val != "" {
		envProxyConfig.HTTPProxy = val
		envProxyConfig.HTTPSProxy = val
	}
	if val := os.Getenv("ALL_PROXY"); val != "" {
		envProxyConfig.HTTPProxy = val
		envProxyConfig.HTTPSProxy = val
	}
	envProxyFunc = envProxyConfig.ProxyFunc()
}
