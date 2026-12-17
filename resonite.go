package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

type ResonitePreview struct {
	Type         string             `json:"type"`
	Ended        bool               `json:"ended"`
	TitleParts   []ResoniteTextPart `json:"titleParts"`
	Creator      string             `json:"creator"`
	Launch       string             `json:"launch"`
	Visits       int                `json:"visits"`
	CurrentUsers int                `json:"currentUsers"`
	MaxUsers     int                `json:"maxUsers"`
}

type ResoniteTextPart struct {
	Text  string `json:"text"`
	Color string `json:"color,omitempty"`
}

var (
	resoniteAPI       = "https://api.resonite.com"
	resoniteOwnerID   = regexp.MustCompile(`^[UG]-[a-zA-Z0-9._-]{1,128}$`)
	resoniteRecordID  = regexp.MustCompile(`^R-[a-zA-Z0-9_-]{1,128}$`)
	resoniteSessionID = regexp.MustCompile(`^S-[a-zA-Z0-9_:-]{1,190}$`)
	resoniteTag       = regexp.MustCompile(`<[^>]{0,256}>`)
	resoniteColorTag  = regexp.MustCompile(`^<color(?:=|\s)\s*["']?([^"'>\s]+)["']?\s*>$`)
	resoniteHexColor  = regexp.MustCompile(`^#(?:[a-f\d]{3,4}|[a-f\d]{6}|[a-f\d]{8})$`)
	resoniteAsset     = regexp.MustCompile(`^resdb:///([a-f\d]{64})`)
)

var resonitePalette = map[string]string{
	"hero.yellow": "#f8f770", "hero.green": "#59eb5c", "hero.red": "#ff7676", "hero.purple": "#ba64f2", "hero.cyan": "#61d1fa", "hero.orange": "#e69e50",
	"neutrals.dark": "#11151d", "neutrals.mid": "#2b2f35", "neutrals.mid-light": "#86888b", "neutrals.light": "#e1e1e0",
	"mid.yellow": "#a0a14e", "mid.green": "#3f9e44", "mid.red": "#ae5458", "mid.purple": "#824aab", "mid.cyan": "#458fab", "mid.orange": "#976c3d",
	"sub.yellow": "#484a2c", "sub.green": "#24512c", "sub.red": "#5d323a", "sub.purple": "#492f64", "sub.cyan": "#284c5d", "sub.orange": "#48392a",
	"dark.yellow": "#2b2e26", "dark.green": "#192d24", "dark.red": "#1a1318", "dark.purple": "#241e35", "dark.cyan": "#1a2a36", "dark.orange": "#292423",
	"white": "#ffffff", "black": "#000000", "gray": "#808080", "red": "#ff0000", "green": "#008000", "blue": "#0000ff", "yellow": "#ffff00", "cyan": "#00ffff",
	"magenta": "#ff00ff", "orange": "#ffa500", "purple": "#800080", "lime": "#00ff00", "pink": "#ffc0cb", "brown": "#a52a2a",
}

// Resonite の名前や説明はリッチテキスト。タグを落とし、色だけを検証済みの値として残す
func resoniteText(source string) ([]ResoniteTextPart, string) {
	parts := []ResoniteTextPart{}
	plain := ""
	colors := []string{}
	add := func(text string) {
		if text == "" {
			return
		}
		color := ""
		if len(colors) > 0 {
			color = colors[len(colors)-1]
		}
		if n := len(parts); n > 0 && parts[n-1].Color == color {
			parts[n-1].Text += text
		} else {
			parts = append(parts, ResoniteTextPart{Text: text, Color: color})
		}
		plain += text
	}
	offset := 0
	for _, loc := range resoniteTag.FindAllStringIndex(source, -1) {
		add(source[offset:loc[0]])
		offset = loc[1]
		tag := strings.ToLower(source[loc[0]:loc[1]])
		if match := resoniteColorTag.FindStringSubmatch(tag); match != nil {
			color := resonitePalette[match[1]]
			if resoniteHexColor.MatchString(match[1]) {
				color = match[1]
			}
			colors = append(colors, color)
		} else if strings.HasPrefix(tag, "</color") {
			if len(colors) > 0 {
				colors = colors[:len(colors)-1]
			}
		} else if strings.HasPrefix(tag, "<br") {
			add("\n")
		}
	}
	add(source[offset:])
	return parts, strings.TrimSpace(plain)
}

// ttl が 0 でなければ Resonite のワールドかセッションのリンク。summary が nil なら通常の OGP にフォールバックする
func resoniteSummary(u *url.URL) (*Summary, int32) {
	path := u.Path
	if u.Scheme == "https" && u.Host == "api.resonite.com" && strings.HasPrefix(path, "/open/") {
		path = path[len("/open"):]
	} else if u.Scheme != "https" || u.Host != "go.resonite.com" {
		return nil, 0
	}
	const ttl = 60

	parts := strings.Split(strings.Trim(path, "/"), "/")
	preview := ResonitePreview{}
	endpoint := ""
	if len(parts) == 3 && (parts[0] == "world" || parts[0] == "record") && resoniteOwnerID.MatchString(parts[1]) && resoniteRecordID.MatchString(parts[2]) {
		preview.Type = "world"
		preview.Launch = "resrec:///" + parts[1] + "/" + parts[2]
		endpoint = "/users/" + parts[1] + "/records/" + parts[2]
	} else if len(parts) == 2 && parts[0] == "session" && resoniteSessionID.MatchString(parts[1]) {
		preview.Type = "session"
		preview.Launch = "ressession:///" + parts[1]
		endpoint = "/sessions/" + parts[1]
	} else {
		return nil, 0
	}

	req, _ := http.NewRequest("GET", resoniteAPI+endpoint, nil)
	req.Header.Set("User-Agent", useragent)
	res, err := client.Do(req)
	if err != nil {
		return nil, ttl
	}
	defer res.Body.Close()

	var data struct {
		Name        string
		Description string

		RecordType   string
		IsPublic     bool
		OwnerName    string
		Visits       int
		ThumbnailURI string

		AccessLevel     string
		HideFromListing bool
		HasEnded        bool
		IsValid         bool
		HostUsername    string
		JoinedUsers     int
		MaxUsers        int
		ThumbnailURL    string
	}
	// ワールドのレコードはアセットの一覧を含むので大きい
	if res.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(res.Body, 4*1024*1024)).Decode(&data) != nil {
		return nil, ttl
	}

	summary := Summary{Resonite: &preview}
	preview.TitleParts, summary.Title = resoniteText(data.Name)
	_, summary.Description = resoniteText(data.Description)
	if summary.Title == "" {
		return nil, ttl
	}

	if preview.Type == "world" {
		if data.RecordType != "world" || !data.IsPublic {
			return nil, ttl
		}
		_, preview.Creator = resoniteText(data.OwnerName)
		preview.Visits = data.Visits
		if asset := resoniteAsset.FindStringSubmatch(data.ThumbnailURI); asset != nil {
			summary.Thumbnail = "https://assets.resonite.com/" + asset[1]
		}
	} else {
		if (data.AccessLevel != "Anyone" && data.AccessLevel != "RegisteredUsers") || data.HideFromListing || (!data.HasEnded && !data.IsValid) {
			return nil, ttl
		}
		preview.Ended = data.HasEnded
		_, preview.Creator = resoniteText(data.HostUsername)
		// totalJoinedUsers は入れ子のセッションも数えるので maxUsers と比べられない
		preview.CurrentUsers = data.JoinedUsers
		preview.MaxUsers = data.MaxUsers
		summary.Thumbnail = data.ThumbnailURL
	}

	return &summary, ttl
}
