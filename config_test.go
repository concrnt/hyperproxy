package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/bradfitz/gomemcache/memcache"
	"github.com/labstack/echo/v4"
)

func TestConfigDirectoryIsMerged(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a.yaml"), []byte("server:\n  port: 8000\nuserAgents:\n  a.example: ua-a\n"), 0o644)
	os.Mkdir(filepath.Join(dir, "..data"), 0o755)
	os.WriteFile(filepath.Join(dir, "b.yaml"), []byte("backends:\n  memcachedAddr: memcached:11211\nuserAgents:\n  b.example: ua-b\n"), 0o644)
	t.Setenv("HYPERPROXY_CONFIG", dir)

	got, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if got.Server.Port != "8000" || got.Backends.MemcachedAddr != "memcached:11211" {
		t.Errorf("got %+v", got)
	}
	if got.UserAgents["a.example"] != "ua-a" || got.UserAgents["b.example"] != "ua-b" {
		t.Errorf("userAgents = %v", got.UserAgents)
	}
}

func TestEnvOverridesConfigFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "config.yaml")
	os.WriteFile(file, []byte("server:\n  port: 8000\nbackends:\n  memcachedAddr: from-file:11211\nimage:\n  resizeConcurrency: 2\n"), 0o644)
	t.Setenv("HYPERPROXY_CONFIG", file)
	t.Setenv("PORT", "9000")
	t.Setenv("HYPERPROXY_RESIZE_CONCURRENCY", "4")

	got, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if got.Server.Port != "9000" || got.Image.ResizeConcurrency != 4 {
		t.Errorf("env did not win: %+v", got)
	}
	if got.Backends.MemcachedAddr != "from-file:11211" {
		t.Errorf("memcachedAddr = %q, want the file's value", got.Backends.MemcachedAddr)
	}
}

func TestMissingExplicitConfigFails(t *testing.T) {
	t.Setenv("HYPERPROXY_CONFIG", filepath.Join(t.TempDir(), "nope"))
	if _, err := loadConfig(); err == nil {
		t.Error("want an error")
	}
}

func TestUserAgentIsOverriddenPerHost(t *testing.T) {
	useUnguardedClient(t)
	mc = memcache.New("127.0.0.1:1")

	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("User-Agent")
	}))
	defer srv.Close()

	fetch := func() string {
		req := httptest.NewRequest(http.MethodGet, "/summary?url="+url.QueryEscape(srv.URL+"/"), nil)
		SummaryHandler(echo.New().NewContext(req, httptest.NewRecorder()))
		return got
	}

	if ua := fetch(); ua != "hyperproxy bot" {
		t.Errorf("default user agent = %q", ua)
	}

	config.UserAgents = map[string]string{"127.0.0.1": "custom"}
	t.Cleanup(func() { config.UserAgents = nil })
	if ua := fetch(); ua != "custom" {
		t.Errorf("overridden user agent = %q", ua)
	}
}
