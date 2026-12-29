package app

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/nya-owo/cloudy/internal/memuse"
	"github.com/nya-owo/cloudy/internal/music"
)

// testPerf is a perfLog that keeps its lines, what happened without the
// numbers, on a clock and with a memory the test sets.
type testPerf struct {
	perfLog
	at    time.Time
	mb    uint64
	lines []string
}

func newTestPerf() *testPerf {
	p := &testPerf{at: time.Unix(1000, 0), mb: 200}
	p.now = func() time.Time { return p.at }
	p.read = func() memuse.Use { return memuse.Use{Private: p.mb << 20, Commit: p.mb << 20} }
	p.note = func(format string, args ...any) {
		what, _, _ := strings.Cut(fmt.Sprintf(format, args...), " | ")
		p.lines = append(p.lines, what)
	}
	return p
}

// wait looks every two seconds for d, as the app does.
func (p *testPerf) wait(d time.Duration) {
	for end := p.at.Add(d); p.at.Before(end); {
		p.at = p.at.Add(2 * time.Second)
		p.look()
	}
}

func (p *testPerf) want(t *testing.T, lines ...string) {
	t.Helper()
	if !slices.Equal(p.lines, lines) {
		t.Errorf("wrote %q, want %q", p.lines, lines)
	}
	p.lines = nil
}

// Each change has a line, and one on what it came to once it settled; the
// same again, as every frame says, has none.
func TestPerfLogChanges(t *testing.T) {
	p := newTestPerf()
	song := music.TrackKey{Ref: neteaseRef(1)}
	p.follow(perfState{page: pageHome}, 0)
	p.follow(perfState{page: pageHome}, 0)
	p.want(t, "first page home")
	p.follow(perfState{page: pagePlaylist}, 0)
	p.wait(2 * time.Second)
	p.follow(perfState{page: pagePlaylist, song: song, np: true}, 0)
	p.wait(20 * time.Second)
	p.want(t, "page home -> playlist", "song changed, now playing opened", "settled")
	p.follow(perfState{page: pagePlaylist, song: song, lyrics: true}, 0)
	p.want(t, "now playing closed, desktop lyrics opened")
}

// Memory that jumps has a line, once, also with no change before it; memory
// that grows slowly has none.
func TestPerfLogJumps(t *testing.T) {
	p := newTestPerf()
	p.wait(10 * time.Second)
	p.mb += 420
	p.wait(20 * time.Second)
	p.want(t, "jumped +420 MB in 2 s")
	for range 20 {
		p.mb += 20
		p.wait(2 * time.Second)
	}
	p.want(t)
}

// A line names the kind of page alone, whatever it shows.
func TestPerfLogNamesNothing(t *testing.T) {
	p := newTestPerf()
	var got string
	p.note = func(format string, args ...any) { got = fmt.Sprintf(format, args...) }
	p.follow(perfState{page: pageSearch, song: music.TrackKey{Ref: neteaseRef(186016)}, np: true}, 24<<20)
	if want := "first page search | 200 MB, commit 200, go 0 + 0 free, covers 24 | on search, now playing"; got != want {
		t.Errorf("wrote %q, want %q", got, want)
	}
}

// Background periodic checks skip reading graphics memory when nothing needs
// logging, and invoke both the graphics reader and the log writer without
// holding perfLog.mu so neither can deadlock or block the UI thread.
func TestPerfLogBackgroundDefersGraphicsAndWritesUnlocked(t *testing.T) {
	p := newTestPerf()
	graphicsCalls := 0
	readG := func() (ui.GraphicsMemory, bool) {
		graphicsCalls++
		// Must not hold p.mu while dispatching to the main thread.
		_, _, _ = p.last()
		return ui.GraphicsMemory{Images: 12 << 20, Drawings: 4 << 20}, true
	}
	var wrote []string
	p.note = func(format string, args ...any) {
		// Disk writes must also run without holding p.mu.
		_, _, _ = p.last()
		wrote = append(wrote, fmt.Sprintf(format, args...))
	}

	// Quiet ticks never ask for graphics memory or write lines.
	for range 5 {
		p.at = p.at.Add(2 * time.Second)
		p.lookFromBackground(readG)
	}
	if graphicsCalls != 0 || len(wrote) != 0 {
		t.Fatalf("quiet ticks called graphics=%d wrote=%d, want 0", graphicsCalls, len(wrote))
	}

	// A memory jump asks for graphics once and includes it in the written line.
	p.mb += 300
	p.at = p.at.Add(2 * time.Second)
	p.lookFromBackground(readG)
	if graphicsCalls != 1 || len(wrote) != 1 {
		t.Fatalf("after jump: graphics=%d wrote=%d", graphicsCalls, len(wrote))
	}
	if !strings.Contains(wrote[0], "pictures 12 + 4") {
		t.Fatalf("missing graphics snapshot in line: %q", wrote[0])
	}
}
