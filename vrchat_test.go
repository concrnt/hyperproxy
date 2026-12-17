package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

const testWorldID = "wrld_4432ea9b-729c-46e3-8eaf-846aa0a37fdd"

func serveVRChat(t *testing.T, handler http.HandlerFunc) *[]string {
	requested := []string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requested = append(requested, r.URL.Path)
		handler(w, r)
	}))
	oldClient, oldAPI := client, vrchatAPI
	client, vrchatAPI = srv.Client(), srv.URL
	vrchatRetryAt.Store(0)
	t.Cleanup(func() {
		srv.Close()
		client, vrchatAPI = oldClient, oldAPI
	})
	return &requested
}

func mustParse(t *testing.T, raw string) *url.URL {
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func TestVRChatWorld(t *testing.T) {
	serveVRChat(t, func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"id":"` + testWorldID + `","name":"Home","description":"desc","authorName":"vrchat","imageUrl":"https://api.vrchat.cloud/api/1/file/x","releaseStatus":"public","capacity":32,"recommendedCapacity":8,"visits":100,"favorites":10}`))
	})

	for _, link := range []string{
		"https://vrchat.com/home/world/" + testWorldID,
		"https://vrchat.com/home/world/" + testWorldID + "/info",
		"https://vrchat.com/home/launch?worldId=" + testWorldID,
	} {
		summary, ttl := vrchatSummary(mustParse(t, link))
		if summary == nil || ttl == 0 {
			t.Fatalf("%s: no summary", link)
		}
		if summary.Title != "Home" || summary.Description != "desc" || summary.Thumbnail != "https://api.vrchat.cloud/api/1/file/x" {
			t.Errorf("%s: unexpected summary %+v", link, summary)
		}
		if got := *summary.VRChat; got != (VRChatPreview{Author: "vrchat", Capacity: 32, RecommendedCapacity: 8, Visits: 100, Favorites: 10}) {
			t.Errorf("%s: unexpected preview %+v", link, got)
		}
	}
}

func TestVRChatPublicInstance(t *testing.T) {
	serveVRChat(t, func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"type":"public","accessType":"public","region":"jp","ageGate":null,"capacity":16,"recommendedCapacity":4,"world":{"name":"Home","releaseStatus":"public","capacity":32}}`))
	})

	summary, _ := vrchatSummary(mustParse(t, "https://vrchat.com/home/launch?worldId="+testWorldID+"&instanceId=12345~region(jp)"))
	if summary == nil || summary.VRChat.Instance == nil {
		t.Fatal("no instance preview")
	}
	if got := *summary.VRChat.Instance; got != (VRChatInstance{Number: "12345", Region: "JP"}) {
		t.Errorf("unexpected instance %+v", got)
	}
	if summary.VRChat.Capacity != 16 || summary.VRChat.RecommendedCapacity != 4 {
		t.Errorf("capacity should come from the instance: %+v", summary.VRChat)
	}
}

func TestVRChatPrivateInstanceIsNotSent(t *testing.T) {
	requested := serveVRChat(t, func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"name":"Home","releaseStatus":"public"}`))
	})

	summary, _ := vrchatSummary(mustParse(t, "https://vrchat.com/home/launch?worldId="+testWorldID+"&instanceId=12345~private(usr_c1644b5b-3ca4-45b4-97c6-a2a0de70d469)~nonce(secret)"))
	if summary == nil || summary.VRChat.Instance != nil {
		t.Fatalf("expected a world preview without instance, got %+v", summary)
	}
	for _, path := range *requested {
		if strings.Contains(path, "instances") {
			t.Errorf("private instance was sent to the API: %s", path)
		}
	}
}

func TestVRChatNonPublicWorldFallsBack(t *testing.T) {
	serveVRChat(t, func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"name":"Secret","releaseStatus":"private"}`))
	})

	summary, ttl := vrchatSummary(mustParse(t, "https://vrchat.com/home/world/"+testWorldID))
	if summary != nil || ttl == 0 {
		t.Errorf("expected fallback with a short ttl, got %+v ttl=%d", summary, ttl)
	}
}

func TestVRChatBacksOffAfterRateLimit(t *testing.T) {
	requested := serveVRChat(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
	})

	vrchatSummary(mustParse(t, "https://vrchat.com/home/world/"+testWorldID))
	vrchatSummary(mustParse(t, "https://vrchat.com/home/world/"+testWorldID))
	if len(*requested) != 1 {
		t.Errorf("expected 1 request while backing off, got %d", len(*requested))
	}
}

func TestVRChatIgnoresOtherLinks(t *testing.T) {
	for _, link := range []string{
		"https://example.com/home/world/" + testWorldID,
		"http://vrchat.com/home/world/" + testWorldID,
		"https://vrchat.com/home/user/usr_c1644b5b-3ca4-45b4-97c6-a2a0de70d469",
		"https://vrchat.com/home/world/wrld_invalid",
	} {
		if summary, ttl := vrchatSummary(mustParse(t, link)); summary != nil || ttl != 0 {
			t.Errorf("%s: expected to be ignored", link)
		}
	}
}
