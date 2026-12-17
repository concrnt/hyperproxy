package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

type VRChatPreview struct {
	Author              string          `json:"author"`
	Capacity            int             `json:"capacity"`
	RecommendedCapacity int             `json:"recommendedCapacity"`
	Visits              int             `json:"visits"`
	Favorites           int             `json:"favorites"`
	Instance            *VRChatInstance `json:"instance,omitempty"`
}

type VRChatInstance struct {
	Number  string `json:"number"`
	Region  string `json:"region"`
	Group   bool   `json:"group"`
	AgeGate bool   `json:"ageGate"`
}

type vrchatWorld struct {
	ID                  string
	Name                string
	Description         string
	AuthorName          string
	ImageURL            string
	ReleaseStatus       string
	Capacity            int
	RecommendedCapacity int
	Visits              int
	Favorites           int
}

var (
	vrchatAPI     = "https://api.vrchat.cloud/api/1"
	vrchatWorldID = regexp.MustCompile(`^wrld_[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}$`)
	// 招待トークンやユーザー ID が入る非公開インスタンスの ID は VRChat の API に送らない
	vrchatPublicInstance = regexp.MustCompile(`^\d{1,10}(?:~group\(grp_[0-9a-f-]{36}\)~groupAccessType\(public\))?(?:~ageGate)?(?:~region\([a-z]{2,4}\))?$`)
	vrchatRetryAt        atomic.Int64
)

// ttl が 0 でなければ VRChat のワールドのリンク。summary が nil なら通常の OGP にフォールバックする
func vrchatSummary(u *url.URL) (*Summary, int32) {
	if u.Scheme != "https" || (u.Host != "vrchat.com" && u.Host != "vrch.at") {
		return nil, 0
	}
	const ttl = 60 * 5

	// 短縮リンクは Location だけ読んで vrchat.com の URL に解決する
	noRedirect := *client
	noRedirect.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	for hop := 0; u.Host == "vrch.at" || strings.HasPrefix(u.Path, "/i/"); hop++ {
		if hop == 2 {
			return nil, ttl
		}
		req, _ := http.NewRequest("GET", u.String(), nil)
		req.Header.Set("User-Agent", useragent)
		res, err := noRedirect.Do(req)
		if err != nil {
			return nil, ttl
		}
		res.Body.Close()
		location, err := res.Location()
		if err != nil || location.Scheme != "https" || location.Host != "vrchat.com" {
			return nil, ttl
		}
		u = location
	}

	path := strings.TrimSuffix(u.Path, "/")
	worldID := u.Query().Get("worldId")
	instanceID := u.Query().Get("instanceId")
	if path != "/home/launch" {
		worldID = strings.TrimSuffix(strings.TrimPrefix(path, "/home/world/"), "/info")
		instanceID = ""
	}
	if !vrchatWorldID.MatchString(worldID) {
		return nil, 0
	}

	get := func(target string, v any) bool {
		if time.Now().Unix() < vrchatRetryAt.Load() {
			return false
		}
		req, _ := http.NewRequest("GET", target, nil)
		req.Header.Set("User-Agent", useragent)
		res, err := client.Do(req)
		if err != nil {
			return false
		}
		defer res.Body.Close()
		if res.StatusCode == http.StatusTooManyRequests || res.StatusCode >= 500 {
			retryAfter, _ := strconv.Atoi(res.Header.Get("Retry-After"))
			vrchatRetryAt.Store(time.Now().Unix() + int64(max(retryAfter, 60)))
		}
		return res.StatusCode == http.StatusOK && json.NewDecoder(io.LimitReader(res.Body, MaxSummaryBytes)).Decode(v) == nil
	}

	var world vrchatWorld
	preview := VRChatPreview{}
	if vrchatPublicInstance.MatchString(instanceID) {
		var instance struct {
			Type                string
			AccessType          string
			Region              string
			AgeGate             bool
			Capacity            int
			RecommendedCapacity int
			World               vrchatWorld
		}
		if get(vrchatAPI+"/instances/"+worldID+":"+instanceID, &instance) &&
			((instance.Type == "public" && instance.AccessType == "public") || (instance.Type == "group" && instance.AccessType == "groupPublic")) {
			world = instance.World
			world.Capacity = instance.Capacity
			world.RecommendedCapacity = instance.RecommendedCapacity
			number, _, _ := strings.Cut(instanceID, "~")
			preview.Instance = &VRChatInstance{
				Number:  number,
				Region:  strings.ToUpper(instance.Region),
				Group:   instance.Type == "group",
				AgeGate: instance.AgeGate,
			}
		}
	}
	if preview.Instance == nil && !get(vrchatAPI+"/worlds/"+worldID, &world) {
		return nil, ttl
	}
	if world.ReleaseStatus != "public" || world.Name == "" {
		return nil, ttl
	}

	preview.Author = world.AuthorName
	preview.Capacity = world.Capacity
	preview.RecommendedCapacity = world.RecommendedCapacity
	preview.Visits = world.Visits
	preview.Favorites = world.Favorites

	return &Summary{
		Title:       world.Name,
		Description: world.Description,
		Thumbnail:   world.ImageURL,
		VRChat:      &preview,
	}, ttl
}
