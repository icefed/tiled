package tiled

import (
	"net/http"
	"reflect"
	"testing"
)

func TestProxyConfigClone(t *testing.T) {
	config := ProxyConfig{
		Auth: &Auth{
			Username: "username",
			Password: "password",
		},
		Address: "localhost:8080",
	}
	want := ProxyConfig{
		Auth: &Auth{
			Username: "username",
			Password: "password",
		},
		Address: "localhost:8080",
	}
	if got := config.Clone(); !reflect.DeepEqual(got, want) {
		t.Errorf("config.Clone() = %v, want %v", got, want)
	}
}

func TestProxyConfig_generateURL(t *testing.T) {
	tests := []struct {
		name   string
		config ProxyConfig
		want   string
	}{
		{
			name: "no proxy",
			config: ProxyConfig{
				Auth: &Auth{
					Username: "",
					Password: "",
				},
				Address: "",
			},
			want: "",
		}, {
			name: "http with auth",
			config: ProxyConfig{
				Auth: &Auth{
					Username: "username",
					Password: "password",
				},
				Address: "localhost:8080",
			},
			want: "http://username:password@localhost:8080",
		}, {
			name: "https",
			config: ProxyConfig{
				Auth: &Auth{
					Username: "",
					Password: "",
				},
				Scheme:  "https",
				Address: "localhost:8080",
			},
			want: "https://localhost:8080",
		}, {
			name: "socks5",
			config: ProxyConfig{
				Auth: &Auth{
					Username: "",
					Password: "",
				},
				Scheme:  "socks5",
				Address: "localhost:8080",
			},
			want: "socks5://localhost:8080",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := &ProxyConfig{
				Auth:    tt.config.Auth,
				Scheme:  tt.config.Scheme,
				Address: tt.config.Address,
			}
			if got := c.generateURL(); got != tt.want {
				t.Errorf("ProxyConfig.generateURL() = %v, want %v", got, tt.want)
			}
		})
	}
}

func Test_proxyFunc(t *testing.T) {
	type args struct{}
	tests := []struct {
		name   string
		config *ProxyConfig
		envs   map[string]string
		req    *http.Request
		want   string
	}{
		{
			name: "no proxy",
			config: &ProxyConfig{
				Scheme:  "http",
				Address: "localhost:8080",
			},
			// httpproxy.FromEnvironment prefers uppercase NO_PROXY over
			// lowercase no_proxy, so set both to override the environment.
			envs: map[string]string{
				"NO_PROXY": "example.com",
				"no_proxy": "example.com",
			},
			req: func() *http.Request {
				req, _ := http.NewRequest("GET", "http://example.com", nil)
				return req
			}(),
			want: "",
		}, {
			name:   "http proxy",
			config: &ProxyConfig{},
			envs: map[string]string{
				"ALL_PROXY": "http://localhost:8080",
				"all_proxy": "http://localhost:8080",
			},
			req: func() *http.Request {
				req, _ := http.NewRequest("GET", "http://example.com", nil)
				return req
			}(),
			want: "http://localhost:8080",
		}, {
			name:   "https proxy",
			config: &ProxyConfig{},
			envs: map[string]string{
				"ALL_PROXY": "https://localhost:8080",
				"all_proxy": "https://localhost:8080",
			},
			req: func() *http.Request {
				req, _ := http.NewRequest("GET", "https://example.com", nil)
				return req
			}(),
			want: "https://localhost:8080",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for k, v := range tt.envs {
				t.Setenv(k, v)
			}
			initProxy()
			gotURL, err := tt.config.ProxyFunc()(tt.req)
			if err != nil {
				t.Errorf("proxyFunc() error = %v", err)
				return
			}
			got := ""
			if gotURL != nil {
				got = gotURL.String()
			}
			if got != tt.want {
				t.Errorf("proxyFunc() = %v, want %v", got, tt.want)
			}
		})
	}
}
