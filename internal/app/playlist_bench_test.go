package app

import (
	"bytes"
	"crypto/aes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/nya-owo/cloudy/internal/music"
	"github.com/nya-owo/cloudy/internal/plugin"
)

// BenchmarkLongPlaylist separates the source's work (including the simulated
// round trips) from the first frame showing its songs. Set CLOUDY_DEV_NETEASE_PLUGIN
// to a built plugin directory to compare it with the bundled version.
func BenchmarkLongPlaylist(b *testing.B) {
	dir := os.Getenv("CLOUDY_DEV_NETEASE_PLUGIN")
	if dir == "" {
		root := b.TempDir()
		if err := bundledNetEase.Settle(root, true); err != nil {
			b.Fatal(err)
		}
		dir = filepath.Join(root, music.NetEase)
	}
	const n = 5000
	replies := playlistReplies(b, n)
	old := http.DefaultTransport
	http.DefaultTransport = replies
	b.Cleanup(func() { http.DefaultTransport = old })
	p, err := plugin.Load(dir, b.TempDir(), plugin.Host{Secrets: pluginSecrets{testPluginSecrets{}}})
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(p.Close)
	// The plugin is already running by the time the sidebar shows saved playlists.
	if _, err := p.Playlist(b.Context(), "9"); err != nil {
		b.Fatal(err)
	}
	for _, delay := range []time.Duration{0, 80 * time.Millisecond} {
		b.Run(delay.String(), func(b *testing.B) {
			replies.delay = delay
			var source, frame time.Duration
			var requests int
			for b.Loop() {
				b.StopTimer()
				a := newTestApp()
				a.settings = defaultSettings()
				a.profile = &music.Account{ID: "1"}
				a.saved = []music.Playlist{{ID: "9", Name: "收藏", TrackCount: n}}
				a.route = route{page: pagePlaylist, ref: neteaseRef(9)}
				a.loadingPl[a.route.ref] = true
				tt := ui.NewTester(a.view, 1200, 800)
				settle(tt)
				b.StartTimer()
				start := time.Now()
				pl, err := p.Playlist(b.Context(), "9")
				if err != nil {
					b.Fatal(err)
				}
				received := time.Now()
				a.playlistAnswered(a.accountGen, a.route.ref, pl, nil)
				a.redraw()
				tt.Frame()
				source += received.Sub(start)
				frame += time.Since(received)
				b.StopTimer()
				if len(a.trackRow) != n || pl.Tracks[0].ID != "9007199254740993" {
					b.Fatalf("wrong playlist: %d rows", len(a.trackRow))
				}
				requests += 1 + int(replies.batch.Load())
				tt.Close()
				b.StartTimer()
			}
			b.ReportMetric(source.Seconds()*1000/float64(b.N), "ms/source")
			b.ReportMetric(frame.Seconds()*1000/float64(b.N), "ms/frame")
			b.ReportMetric(float64(requests)/float64(b.N), "requests/op")
		})
	}
}

// BenchmarkLongPlaylistProgressive measures time to first screen (Phase 1
// PlaylistHead + first UI frame) and time to full hydration (Phase 2).
func BenchmarkLongPlaylistProgressive(b *testing.B) {
	dir := os.Getenv("CLOUDY_DEV_NETEASE_PLUGIN")
	if dir == "" {
		b.Skip("set CLOUDY_DEV_NETEASE_PLUGIN to a plugin supporting cloudy.library.playlistHead")
	}
	const n = 5000
	replies := playlistReplies(b, n)
	old := http.DefaultTransport
	http.DefaultTransport = replies
	b.Cleanup(func() { http.DefaultTransport = old })
	p, err := plugin.Load(dir, b.TempDir(), plugin.Host{Secrets: pluginSecrets{testPluginSecrets{}}})
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(p.Close)
	oldSources := sources
	sources = &music.Sources{}
	sources.Set(p)
	b.Cleanup(func() { sources = oldSources })
	// Warm the JS VM just as BenchmarkLongPlaylist does.
	if _, err := sourcePlaylistHead(b.Context(), neteaseRef(9), playlistHeadLimit); err != nil {
		b.Fatal(err)
	}
	for _, delay := range []time.Duration{0, 80 * time.Millisecond} {
		b.Run(delay.String(), func(b *testing.B) {
			replies.delay = delay
			var firstScreen, fullTotal time.Duration
			for b.Loop() {
				b.StopTimer()
				a := newTestApp()
				a.settings = defaultSettings()
				a.profile = &music.Account{ID: "1"}
				a.saved = []music.Playlist{{ID: "9", Name: "收藏", TrackCount: n}}
				ref := neteaseRef(9)
				a.route = route{page: pagePlaylist, ref: ref}
				var qMu sync.Mutex
				var q []func()
				wake := make(chan struct{}, 64)
				a.testMain = func(fn func()) {
					qMu.Lock()
					q = append(q, fn)
					qMu.Unlock()
					select {
					case wake <- struct{}{}:
					default:
					}
				}
				drain := func() {
					for {
						qMu.Lock()
						if len(q) == 0 {
							qMu.Unlock()
							return
						}
						fns := q
						q = nil
						qMu.Unlock()
						for _, fn := range fns {
							fn()
						}
					}
				}
				tt := ui.NewTester(a.view, 1200, 800)
				settle(tt)
				b.StartTimer()
				start := time.Now()
				a.askPlaylist(ref)
				var firstAt time.Time
				for {
					drain()
					if firstAt.IsZero() && a.playlists[ref] != nil {
						a.redraw()
						tt.Frame()
						firstAt = time.Now()
					}
					if a.playlists[ref] != nil && !a.playlistHydrating(ref) && !a.loadingPl[ref] {
						a.redraw()
						tt.Frame()
						break
					}
					<-wake
				}
				doneAt := time.Now()
				firstScreen += firstAt.Sub(start)
				fullTotal += doneAt.Sub(start)
				b.StopTimer()
				if len(a.trackRow) != n || a.playlists[ref].Tracks[0].ID != "9007199254740993" {
					b.Fatalf("wrong playlist: %d rows", len(a.trackRow))
				}
				tt.Close()
				b.StartTimer()
			}
			b.ReportMetric(firstScreen.Seconds()*1000/float64(b.N), "ms/first-screen")
			b.ReportMetric(fullTotal.Seconds()*1000/float64(b.N), "ms/full")
		})
	}
}

// The initial response has all the songs, with a separate privilege for
// each. Replay the same volume of metadata in the subsequent detail calls.
type playlistTransport struct {
	playlist []byte
	head     []byte
	details  [][]byte
	batch    atomic.Int32
	delay    time.Duration
}

func playlistReplies(b *testing.B, n int) *playlistTransport {
	type object = map[string]any
	marshal := func(v object) []byte {
		data, err := json.Marshal(v)
		if err != nil {
			b.Fatal(err)
		}
		return data
	}
	var ids, songs, privileges []object
	for i := range n {
		id := int64(9007199254740993) + int64(i)
		ids = append(ids, object{"id": id, "at": 1728123456612, "uid": 111222333})
		songs = append(songs, object{
			"id": id, "name": fmt.Sprintf("歌曲 %d", i), "dt": 235000, "fee": 1, "mark": 1048576,
			"ar": []object{{"id": 234243, "name": "歌手"}},
			"al": object{"id": 444009, "name": "专辑", "pic": int64(109951165817900107)},
			"h":  object{"br": 320000, "size": 7800030}, "l": object{"br": 128000, "size": 3120020},
		})
		privileges = append(privileges, object{"id": id, "st": 0, "pl": 320000, "fee": 1, "cs": false})
	}
	headN := min(playlistHeadLimit, n)
	r := &playlistTransport{
		playlist: marshal(object{"code": 200, "privileges": privileges, "playlist": object{
			"id": 9, "name": "收藏", "subscribed": true, "trackCount": n, "trackIds": ids, "tracks": songs,
		}}),
		head: marshal(object{"code": 200, "privileges": privileges[:headN], "playlist": object{
			"id": 9, "name": "收藏", "subscribed": true, "trackCount": n, "trackIds": ids, "tracks": songs[:headN],
		}}),
	}
	for i := 0; i < n; i += 400 {
		end := min(i+400, n)
		r.details = append(r.details, marshal(object{"code": 200, "songs": songs[i:end], "privileges": privileges[i:end]}))
	}
	return r
}

func (r *playlistTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	var body []byte
	switch req.URL.Path {
	case "/api/v6/playlist/detail":
		r.batch.Store(0)
		if req.URL.Query().Get("n") == fmt.Sprint(playlistHeadLimit) {
			body = r.head
		} else {
			body = r.playlist
		}
	case "/eapi/v3/song/detail":
		i := int(r.batch.Add(1)) - 1
		if idx, ok := detailBatchIndex(req, 9007199254740993, 400); ok && idx < len(r.details) {
			i = idx
		}
		if i >= len(r.details) {
			return nil, fmt.Errorf("unexpected detail batch %d", i)
		}
		body = r.details[i]
	default:
		return nil, fmt.Errorf("unexpected request to %s", req.URL.Path)
	}
	time.Sleep(r.delay)
	return &http.Response{Request: req, StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(body))}, nil
}

// detailBatchIndex decrypts the EAPI song/detail request body so concurrent
// workers always receive the exact batch matching the IDs they asked for.
func detailBatchIndex(req *http.Request, baseID int64, batchSize int) (int, bool) {
	if req.Body == nil {
		return 0, false
	}
	raw, err := io.ReadAll(req.Body)
	if err != nil {
		return 0, false
	}
	values, err := url.ParseQuery(string(raw))
	if err != nil {
		return 0, false
	}
	enc, err := hex.DecodeString(values.Get("params"))
	if err != nil || len(enc) == 0 || len(enc)%aes.BlockSize != 0 {
		return 0, false
	}
	block, err := aes.NewCipher([]byte("e82ckenh8dichen8"))
	if err != nil {
		return 0, false
	}
	plain := make([]byte, len(enc))
	for i := 0; i < len(enc); i += aes.BlockSize {
		block.Decrypt(plain[i:i+aes.BlockSize], enc[i:i+aes.BlockSize])
	}
	s := string(plain)
	const marker = `\"id\":`
	at := strings.Index(s, marker)
	if at < 0 {
		return 0, false
	}
	rest := s[at+len(marker):]
	end := 0
	for end < len(rest) && rest[end] >= '0' && rest[end] <= '9' {
		end++
	}
	if end == 0 {
		return 0, false
	}
	id, err := strconv.ParseInt(rest[:end], 10, 64)
	if err != nil || id < baseID {
		return 0, false
	}
	return int((id - baseID) / int64(batchSize)), true
}
