package main

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

func serveResonite(t *testing.T, body string) *string {
	requested := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requested = r.URL.Path
		w.Write([]byte(body))
	}))
	oldClient, oldAPI := client, resoniteAPI
	client, resoniteAPI = srv.Client(), srv.URL
	t.Cleanup(func() {
		srv.Close()
		client, resoniteAPI = oldClient, oldAPI
	})
	return &requested
}

func TestResoniteWorld(t *testing.T) {
	requested := serveResonite(t, `{"name":"<color=hero.red>Red</color> World","description":"<b>desc</b>","recordType":"world","isPublic":true,"ownerName":"owner","visits":42,"thumbnailUri":"resdb:///0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef.webp"}`)

	for _, link := range []string{
		"https://go.resonite.com/world/U-owner/R-record",
		"https://go.resonite.com/record/U-owner/R-record",
		"https://api.resonite.com/open/world/U-owner/R-record",
	} {
		summary, ttl := resoniteSummary(mustParse(t, link))
		if summary == nil || ttl == 0 {
			t.Fatalf("%s: no summary", link)
		}
		if *requested != "/users/U-owner/records/R-record" {
			t.Errorf("%s: requested %s", link, *requested)
		}
		if summary.Title != "Red World" || summary.Description != "desc" || summary.Thumbnail != "https://assets.resonite.com/0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef" {
			t.Errorf("%s: unexpected summary %+v", link, summary)
		}
		want := ResonitePreview{
			Type:       "world",
			TitleParts: []ResoniteTextPart{{Text: "Red", Color: "#ff7676"}, {Text: " World"}},
			Creator:    "owner",
			Launch:     "resrec:///U-owner/R-record",
			Visits:     42,
		}
		if !reflect.DeepEqual(*summary.Resonite, want) {
			t.Errorf("%s: unexpected preview %+v", link, *summary.Resonite)
		}
	}
}

func TestResoniteSession(t *testing.T) {
	requested := serveResonite(t, `{"name":"Party","hostUsername":"host","accessLevel":"Anyone","hideFromListing":false,"hasEnded":false,"isValid":true,"joinedUsers":3,"totalJoinedUsers":9,"maxUsers":16,"thumbnailUrl":"https://thumbnails.resonite.com/x.webp"}`)

	summary, _ := resoniteSummary(mustParse(t, "https://go.resonite.com/session/S-U-host:abc"))
	if summary == nil {
		t.Fatal("no summary")
	}
	if *requested != "/sessions/S-U-host:abc" {
		t.Errorf("requested %s", *requested)
	}
	want := ResonitePreview{
		Type:         "session",
		TitleParts:   []ResoniteTextPart{{Text: "Party"}},
		Creator:      "host",
		Launch:       "ressession:///S-U-host:abc",
		CurrentUsers: 3,
		MaxUsers:     16,
	}
	if !reflect.DeepEqual(*summary.Resonite, want) || summary.Thumbnail != "https://thumbnails.resonite.com/x.webp" {
		t.Errorf("unexpected summary %+v %+v", summary, *summary.Resonite)
	}
}

func TestResoniteNonPublicFallsBack(t *testing.T) {
	cases := map[string]string{
		"https://go.resonite.com/world/U-owner/R-record": `{"name":"Secret","recordType":"world","isPublic":false}`,
		"https://go.resonite.com/record/U-owner/R-item":  `{"name":"Item","recordType":"object","isPublic":true}`,
		"https://go.resonite.com/session/S-private":      `{"name":"Private","accessLevel":"Contacts","hideFromListing":false,"isValid":true}`,
		"https://go.resonite.com/session/S-hidden":       `{"name":"Hidden","accessLevel":"Anyone","hideFromListing":true,"isValid":true}`,
	}
	for link, body := range cases {
		serveResonite(t, body)
		if summary, ttl := resoniteSummary(mustParse(t, link)); summary != nil || ttl == 0 {
			t.Errorf("%s: expected fallback with a short ttl, got %+v ttl=%d", link, summary, ttl)
		}
	}
}

func TestResoniteIgnoresOtherLinks(t *testing.T) {
	for _, link := range []string{
		"https://example.com/world/U-owner/R-record",
		"https://go.resonite.com/",
		"https://go.resonite.com/world/X-owner/R-record",
		"https://api.resonite.com/sessions/S-abc",
	} {
		if summary, ttl := resoniteSummary(mustParse(t, link)); summary != nil || ttl != 0 {
			t.Errorf("%s: expected to be ignored", link)
		}
	}
}

func TestResoniteText(t *testing.T) {
	parts, plain := resoniteText(`<color=#FF0000>a<color="hero.cyan">b</color>c</color><b>d</b><br/>e<color=javascript:x>f`)
	want := []ResoniteTextPart{{Text: "a", Color: "#ff0000"}, {Text: "b", Color: "#61d1fa"}, {Text: "c", Color: "#ff0000"}, {Text: "d\nef"}}
	if !reflect.DeepEqual(parts, want) || plain != "abcd\nef" {
		t.Errorf("unexpected %+v %q", parts, plain)
	}
}
