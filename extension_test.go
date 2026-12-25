package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/bradfitz/gomemcache/memcache"
	"github.com/labstack/echo/v4"
)

func TestSummaryDetectsConcrntJSON(t *testing.T) {
	useUnguardedClient(t)
	mc = memcache.New("127.0.0.1:1")

	theme := `{"meta":{"name":"sunset"},"content":{"text":"#000","link":"#00f","background":"#fff"},"ui":{"text":"#fff","background":"#f80"},"backdrop":{"text":"#fff","background":"#420"},"divider":"#ccc"}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		switch r.URL.Path {
		case "/pack.json":
			fmt.Fprint(w, `{"name":"cats","iconURL":"https://example.com/icon.png","emojis":[{"shortcode":"cat","imageURL":"https://example.com/cat.png"}]}`)
		case "/theme.json":
			fmt.Fprint(w, theme)
		case "/v1theme.json":
			fmt.Fprint(w, `{"palette":{"primary":{"main":"#f80"}}}`)
		case "/other.json":
			fmt.Fprint(w, `{"name":"something else","content":"text"}`)
		}
	}))
	defer srv.Close()

	get := func(path string) Summary {
		req := httptest.NewRequest(http.MethodGet, "/summary?url="+url.QueryEscape(srv.URL+path), nil)
		rec := httptest.NewRecorder()
		if err := SummaryHandler(echo.New().NewContext(req, rec)); err != nil {
			t.Fatalf("SummaryHandler: %v", err)
		}
		var summary Summary
		json.Unmarshal(rec.Body.Bytes(), &summary)
		return summary
	}

	pack := get("/pack.json")
	if !pack.Emojipack || pack.Theme != nil || pack.Title != "cats" || pack.Icon != "https://example.com/icon.png" {
		t.Errorf("emojipack: %+v", pack)
	}

	themed := get("/theme.json")
	if themed.Emojipack || string(themed.Theme) != theme || themed.Title != "sunset" {
		t.Errorf("theme: %+v", themed)
	}

	for _, path := range []string{"/v1theme.json", "/other.json"} {
		if s := get(path); s.Emojipack || s.Theme != nil {
			t.Errorf("%s: %+v", path, s)
		}
	}
}
