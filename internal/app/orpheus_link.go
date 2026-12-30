package app

import (
	"encoding/base64"
	"encoding/json"
	"net/url"
	"strings"

	"github.com/nya-owo/cloudy/internal/music"
)

// Package-level hooks for tests so UI tests never touch the real registry.
var (
	orpheusIsRegistered = orpheusRegistered
	orpheusRegister     = registerOrpheus
	orpheusUnregister   = unregisterOrpheus
)

type orpheusKind int

const (
	orpheusActivate orpheusKind = iota
	orpheusSong
	orpheusPlaylist
	orpheusAlbum
	orpheusArtist
	orpheusUser
	orpheusPodcast
	orpheusProgram
	orpheusSearch
	orpheusTogether
	orpheusUnsupported
)

type orpheusTarget struct {
	kind   orpheusKind
	id     string
	cmd    string // "play", "download", "open", or ""
	query  string // for search
	rawURL string // for together or diagnostics
}

type orpheusJSONPayload struct {
	Type    string          `json:"type"`
	ID      json.RawMessage `json:"id"`
	SongID  json.RawMessage `json:"songId"`
	Cmd     string          `json:"cmd"`
	Action  string          `json:"action"`
	URL     string          `json:"url"`
	Href    string          `json:"href"`
	Keyword string          `json:"keyword"`
}

// orpheusHandled reports whether Cloudy is currently registered as the user's
// orpheus:// protocol handler, caching the lookup until Settings reopens or
// the toggle changes.
func (a *app) orpheusHandled() bool {
	if isolatedProfile {
		return false
	}
	if a.orpheusKnown == nil {
		on := orpheusIsRegistered()
		a.orpheusKnown = &on
	}
	return *a.orpheusKnown
}

// setOrpheusHandled registers or unregisters Cloudy for the current user's
// orpheus:// URL protocol.
func (a *app) setOrpheusHandled(on bool) {
	if isolatedProfile {
		a.toast = "测试配置不修改系统协议关联"
		a.redraw()
		return
	}
	change := orpheusUnregister
	if on {
		change = orpheusRegister
	}
	err := change()
	state := orpheusIsRegistered()
	a.orpheusKnown = &state
	switch {
	case err != nil:
		a.say("orpheus", "更改打开方式失败："+err.Error())
	case state != on:
		msg := "请在 Windows 默认应用中为 orpheus 选择 Cloudy"
		if !on {
			msg = "请在 Windows 默认应用中为 orpheus 选择其他客户端"
		}
		a.say("orpheus", msg)
		if err := openURL("ms-settings:defaultapps?registeredAppUser=Cloudy.Orpheus"); err != nil {
			a.say("orpheus", msg+"（设置未能自动打开）")
		}
	case on:
		a.say("orpheus", "已将网易云音乐网页链接的打开方式设为 Cloudy")
	default:
		a.say("orpheus", "已撤销 Cloudy 对网易云音乐网页链接的接管")
	}
	a.redraw()
}

// openExternalLink handles any external URL or command-line link passed to
// Cloudy (cloudy:// plugin installs and orpheus:// NetEase client links).
func (a *app) openExternalLink(raw string) {
	a.pluginLink(raw)
	a.openOrpheusLink(raw)
}

// parseOrpheusLink parses a NetEase Cloud Music orpheus:// deep link into an
// actionable target. It supports both PC web base64 JSON payloads
// (orpheus://eyJ0eXBlIjoic29uZyIsImlkIjoxODYwMTYsImNtZCI6InBsYXkifQ==) and
// path/query deep links (orpheus://song/186016, orpheus://nm/playlist?id=...,
// orpheus://openurl?url=...).
func parseOrpheusLink(raw string) (orpheusTarget, bool) {
	s := strings.TrimSpace(raw)
	// Support callers that invoke the registered command with --webcmd="orpheus://...".
	if len(s) >= len("--webcmd=") && strings.EqualFold(s[:len("--webcmd=")], "--webcmd=") {
		s = strings.TrimSpace(s[len("--webcmd="):])
		s = strings.Trim(s, `"`)
	}
	if len(s) < len("orpheus://") || !strings.EqualFold(s[:len("orpheus://")], "orpheus://") {
		return orpheusTarget{}, false
	}
	rest := strings.TrimSpace(s[len("orpheus://"):])
	restNoSlash := strings.TrimRight(rest, "/")
	if restNoSlash == "" {
		return orpheusTarget{kind: orpheusActivate, rawURL: s}, true
	}

	// 1. PC web music.163.com base64(JSON) payload.
	if t, ok := parseOrpheusBase64JSON(restNoSlash, s); ok {
		return t, true
	}

	// 2. Standard path/query deep links (y.music.163.com, mobile share, nm/*).
	u, err := url.Parse("orpheus://" + rest)
	if err != nil {
		return orpheusTarget{kind: orpheusUnsupported, rawURL: s}, true
	}
	segs := orpheusSegments(u.Host, u.Path)
	if len(segs) == 0 {
		return orpheusTarget{kind: orpheusActivate, rawURL: s}, true
	}
	q := u.Query()
	cmd := strings.ToLower(strings.TrimSpace(firstNonEmpty(q.Get("cmd"), q.Get("action"))))
	if cmd == "" && strings.EqualFold(q.Get("isDownload"), "true") {
		cmd = "download"
	}

	// Internal shell / home links just activate Cloudy.
	if segs[0] == "orpheus" || segs[0] == "home" || segs[0] == "main" || segs[0] == "native" {
		return orpheusTarget{kind: orpheusActivate, rawURL: s}, true
	}

	// Unwrap orpheus://openurl?url=...
	if segs[0] == "openurl" {
		inner := strings.TrimSpace(firstNonEmpty(q.Get("url"), q.Get("href")))
		if inner == "" {
			return orpheusTarget{kind: orpheusActivate, rawURL: s}, true
		}
		if t, ok := parseEmbeddedNetEaseURL(inner, cmd); ok {
			return t, true
		}
		return orpheusTarget{kind: orpheusUnsupported, rawURL: inner}, true
	}

	// Strip optional leading "nm" namespace (orpheus://nm/song?id=...).
	if segs[0] == "nm" {
		segs = segs[1:]
		if len(segs) == 0 {
			return orpheusTarget{kind: orpheusActivate, rawURL: s}, true
		}
	}

	if segs[0] == "search" {
		kw := strings.TrimSpace(firstNonEmpty(q.Get("keyword"), q.Get("s"), q.Get("q")))
		if kw == "" && len(segs) >= 2 {
			if dec, err := url.PathUnescape(segs[1]); err == nil {
				kw = strings.TrimSpace(dec)
			}
		}
		if kw != "" {
			return orpheusTarget{kind: orpheusSearch, query: kw, rawURL: s}, true
		}
		return orpheusTarget{kind: orpheusActivate, rawURL: s}, true
	}

	if kind, ok := mapOrpheusType(segs[0]); ok {
		id := cleanOrpheusID(firstNonEmpty(
			q.Get("id"),
			q.Get("songId"),
			q.Get("playlistId"),
			q.Get("albumId"),
			q.Get("artistId"),
			q.Get("userId"),
			q.Get("uid"),
			q.Get("radioId"),
			q.Get("programId"),
		))
		if id == "" && len(segs) >= 2 && segs[1] != "home" && segs[1] != "detail" {
			id = cleanOrpheusID(segs[1])
		}
		if id == "" && len(segs) >= 3 {
			id = cleanOrpheusID(segs[2])
		}
		if id != "" {
			return orpheusTarget{kind: kind, id: id, cmd: cmd, rawURL: s}, true
		}
	}

	return orpheusTarget{kind: orpheusUnsupported, rawURL: s}, true
}

func parseOrpheusBase64JSON(payload, raw string) (orpheusTarget, bool) {
	// Skip obvious path/query strings before attempting base64 decode.
	if strings.ContainsAny(payload, "?#") {
		return orpheusTarget{}, false
	}
	candidate := payload
	if strings.Contains(candidate, "%") {
		if unesc, err := url.PathUnescape(candidate); err == nil {
			candidate = strings.TrimRight(strings.TrimSpace(unesc), "/")
		}
	}
	var decoded []byte
	for _, enc := range []*base64.Encoding{
		base64.StdEncoding,
		base64.RawStdEncoding,
		base64.URLEncoding,
		base64.RawURLEncoding,
	} {
		b, err := enc.DecodeString(candidate)
		if err == nil && len(b) > 0 && b[0] == '{' {
			decoded = b
			break
		}
	}
	if len(decoded) == 0 {
		return orpheusTarget{}, false
	}
	var p orpheusJSONPayload
	if err := json.Unmarshal(decoded, &p); err != nil {
		return orpheusTarget{}, false
	}
	cmd := strings.ToLower(strings.TrimSpace(firstNonEmpty(p.Cmd, p.Action)))
	id := cleanOrpheusID(firstNonEmpty(jsonIDString(p.ID), jsonIDString(p.SongID)))
	if kind, ok := mapOrpheusType(p.Type); ok && id != "" {
		return orpheusTarget{kind: kind, id: id, cmd: cmd, rawURL: raw}, true
	}
	if kw := strings.TrimSpace(p.Keyword); kw != "" && strings.EqualFold(strings.TrimSpace(p.Type), "search") {
		return orpheusTarget{kind: orpheusSearch, query: kw, rawURL: raw}, true
	}
	if inner := strings.TrimSpace(firstNonEmpty(p.URL, p.Href)); inner != "" {
		if t, ok := parseEmbeddedNetEaseURL(inner, cmd); ok {
			return t, true
		}
	}
	return orpheusTarget{kind: orpheusUnsupported, rawURL: raw}, true
}

func parseEmbeddedNetEaseURL(raw, cmd string) (orpheusTarget, bool) {
	if cand := togetherCandidate(raw); cand != "" {
		return orpheusTarget{kind: orpheusTogether, rawURL: cand}, true
	}
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return orpheusTarget{}, false
	}
	host := strings.ToLower(u.Hostname())
	if host != "music.163.com" && host != "y.music.163.com" && !strings.HasSuffix(host, ".music.163.com") {
		return orpheusTarget{}, false
	}
	// PC web URLs often place the route in the fragment: https://music.163.com/#/song?id=186016
	pathPart := u.Path
	query := u.Query()
	if frag := strings.TrimSpace(u.Fragment); strings.HasPrefix(frag, "/") {
		if fu, err := url.Parse(frag); err == nil {
			pathPart = fu.Path
			for k, vs := range fu.Query() {
				if !query.Has(k) && len(vs) > 0 {
					query.Set(k, vs[0])
				}
			}
		}
	}
	segs := orpheusSegments("", pathPart)
	if len(segs) > 0 && segs[0] == "m" {
		segs = segs[1:]
	}
	if len(segs) == 0 {
		return orpheusTarget{}, false
	}
	if kind, ok := mapOrpheusType(segs[0]); ok {
		id := cleanOrpheusID(firstNonEmpty(query.Get("id"), query.Get("songId"), query.Get("uid")))
		if id == "" && len(segs) >= 2 && segs[1] != "home" {
			id = cleanOrpheusID(segs[1])
		}
		if id != "" {
			return orpheusTarget{kind: kind, id: id, cmd: cmd, rawURL: raw}, true
		}
	}
	return orpheusTarget{}, false
}

func mapOrpheusType(typ string) (orpheusKind, bool) {
	switch strings.ToLower(strings.TrimSpace(typ)) {
	case "song", "track", "detail":
		return orpheusSong, true
	case "playlist", "list":
		return orpheusPlaylist, true
	case "album":
		return orpheusAlbum, true
	case "artist", "singer":
		return orpheusArtist, true
	case "user", "profile":
		return orpheusUser, true
	case "djradio", "dj", "radio", "podcast":
		return orpheusPodcast, true
	case "program", "djprogram", "voice":
		return orpheusProgram, true
	}
	return orpheusUnsupported, false
}

func orpheusSegments(host, path string) []string {
	var out []string
	if h := strings.ToLower(strings.TrimSpace(host)); h != "" {
		out = append(out, h)
	}
	for part := range strings.SplitSeq(path, "/") {
		part = strings.ToLower(strings.TrimSpace(part))
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}

func jsonIDString(raw json.RawMessage) string {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return ""
	}
	if strings.HasPrefix(s, `"`) {
		var str string
		if err := json.Unmarshal(raw, &str); err == nil {
			return strings.TrimSpace(str)
		}
		return ""
	}
	return s
}

func cleanOrpheusID(id string) string {
	id = strings.TrimSpace(id)
	if id == "" {
		return ""
	}
	for _, r := range id {
		if r < '0' || r > '9' {
			return ""
		}
	}
	return id
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// Startup restores the previous queue and changes the login before links
// run. Only a later choice or playback request supersedes a play link.
type pendingOrpheus struct {
	target      orpheusTarget
	gen, choice int
}

func (t orpheusTarget) plays() bool {
	return t.kind == orpheusSong && t.cmd != "download" ||
		(t.kind == orpheusPlaylist || t.kind == orpheusAlbum) && t.cmd == "play"
}

// openOrpheusLink parses raw as an orpheus:// URL and executes it once
// Cloudy's sources are ready (or buffers it during cold startup).
func (a *app) openOrpheusLink(raw string) bool {
	target, ok := parseOrpheusLink(raw)
	if !ok {
		return false
	}
	if !a.pluginsBooted {
		if target.kind == orpheusSong && target.cmd == "download" {
			a.orpheusDownloads = append(a.orpheusDownloads, target.id)
			return true
		}
		p := &pendingOrpheus{target: target}
		// The OS may deliver a URL before the player is created.
		if target.plays() && a.pl != nil {
			req := a.requestPlay()
			p.gen, p.choice = req.gen, req.choice
		}
		a.pendingOrpheus = p
		return true
	}
	a.applyOrpheusTarget(target)
	return true
}

// consumeOrpheusLink runs any orpheus:// link received before plugins finished
// starting on a cold launch.
func (a *app) consumeOrpheusLink() {
	for _, id := range a.orpheusDownloads {
		a.applyOrpheusTarget(orpheusTarget{kind: orpheusSong, id: id, cmd: "download"})
	}
	a.orpheusDownloads = nil
	p := a.pendingOrpheus
	a.pendingOrpheus = nil
	if p == nil || p.target.plays() && (p.gen != a.playGen || p.choice != a.pl.Choice()) {
		return
	}
	a.applyOrpheusTarget(p.target)
}

func (a *app) applyOrpheusTarget(t orpheusTarget) {
	a.settingsView.open = false
	a.showMain()

	switch t.kind {
	case orpheusActivate:
		a.redraw()
		return
	case orpheusUnsupported:
		a.toast = "暂不支持打开此网易云音乐链接"
		a.redraw()
		return
	case orpheusProgram:
		a.toast = "暂不支持直接打开单期播客链接"
		a.redraw()
		return
	case orpheusTogether:
		a.offerOrpheusInvite(t.rawURL)
		a.redraw()
		return
	case orpheusSearch:
		a.searchFor(route{page: pageSearch, ref: music.Ref{Source: music.NetEase}, query: t.query, kind: music.SearchTracks})
		a.redraw()
		return
	}

	ref := music.Ref{Source: music.NetEase, ID: t.id}
	switch t.kind {
	case orpheusPlaylist:
		a.openPage(route{page: pagePlaylist, ref: ref})
		if t.cmd == "play" {
			a.loadPlaylist(ref, true)
		}
	case orpheusAlbum:
		a.openPage(route{page: pageAlbum, ref: ref})
		if t.cmd == "play" {
			a.requestAlbumPlay(ref)
		}
	case orpheusArtist:
		a.openPage(route{page: pageArtist, ref: ref})
	case orpheusUser:
		a.openPage(route{page: pageUser, ref: ref})
	case orpheusPodcast:
		a.openPage(route{page: pagePodcast, ref: ref})
	case orpheusSong:
		a.openOrpheusSong(ref, t.cmd)
	}
	a.redraw()
}

func (a *app) openOrpheusSong(ref music.Ref, cmd string) {
	details := trackDetails
	if cmd == "download" {
		accGen := a.accountGen
		a.toast = "正在获取歌曲信息…"
		go func() {
			tracks, err := details(ref.Source, []string{ref.ID})
			a.post(func() {
				if accGen != a.accountGen {
					return
				}
				tr, ok := findTrackByRef(tracks, ref)
				if err != nil || !ok {
					a.toast = "未找到该歌曲，无法下载"
					return
				}
				a.startDownload(tr)
			})
		}()
		return
	}

	playReq := a.requestPlay()
	go func() {
		tracks, err := details(ref.Source, []string{ref.ID})
		a.post(func() {
			if !a.acceptPlay(playReq) {
				return
			}
			tr, ok := findTrackByRef(tracks, ref)
			if err != nil || !ok {
				a.toast = "未找到该歌曲"
				return
			}
			if tr.Unavailable {
				a.toast = "该歌曲暂不可播放"
				return
			}
			a.playList([]music.Track{tr}, false)
		})
	}()
}

func findTrackByRef(tracks []music.Track, ref music.Ref) (music.Track, bool) {
	for i := range tracks {
		if tracks[i].Ref() == ref {
			return tracks[i], true
		}
	}
	return music.Track{}, false
}
