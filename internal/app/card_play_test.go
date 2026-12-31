package app

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/nya-owo/cloudy/internal/music"
	"github.com/nya-owo/cloudy/internal/player"
)

// The cover used to start the first song again on every click.
func TestPlaylistCardPauseResume(t *testing.T) {
	a := deckCardsTestApp()
	a.pl.SetMode(player.ModeShuffle)
	pl := a.recPlaylists[0]
	ref := accountRef(pl.ID)
	tracks := []music.Track{missing(t, -11), missing(t, -22), missing(t, -33)}
	tracks[1].Duration = 180000
	a.playlists[ref] = &music.Playlist{ID: ref.ID, Tracks: tracks}
	tt := ui.NewTester(a.view, 1360, 850)
	defer tt.Close()
	settle(tt)
	card, ok := tt.Find(pl.Name)
	if !ok {
		t.Fatal("missing playlist card")
	}
	p := ui.Point{X: card.X + card.W - 29, Y: card.Y + card.W - 29}
	tt.MoveTo(p)
	settle(tt)
	tt.ClickAt(p)
	if !a.pl.Playing() || playsNow(a) != -11 {
		t.Fatal("the cover did not start the playlist")
	}
	a.pl.Jump(1)
	a.pl.Seek(23 * time.Second)
	gen := a.pl.QueueGeneration()
	order, at := a.pl.PlayOrder()
	order = slices.Clone(order)
	delete(a.playlists, ref) // the queue still belongs to this card
	a.redraw()
	for _, playing := range []bool{false, true} {
		settle(tt)
		tt.ClickAt(p)
		if a.pl.Playing() != playing || playsNow(a) != -22 || a.pl.Position() != 23*time.Second {
			t.Fatalf("playing=%v song=%d position=%v", a.pl.Playing(), playsNow(a), a.pl.Position())
		}
		if got, i := a.pl.PlayOrder(); gen != a.pl.QueueGeneration() || i != at || !slices.Equal(order, got) {
			t.Fatal("toggling the card replaced or reshuffled the queue")
		}
	}
}

// A late load cannot override a pause, and two lists with the same songs still switch.
func TestPlaylistCardChoice(t *testing.T) {
	a := newTestApp()
	first := route{page: pagePlaylist, ref: neteaseRef(7)}
	second := route{page: pagePlaylist, ref: neteaseRef(8)}
	tracks := []music.Track{missing(t, -1), missing(t, -2)}
	a.playlists[first.ref] = &music.Playlist{ID: "7", Tracks: tracks}
	a.playCard(first)
	a.pl.Jump(1)
	a.loadingPl[second.ref] = true
	a.playCard(second)
	a.playCard(first)
	a.playlistAnswered(a.accountGen, second.ref, &music.Playlist{ID: "8", Tracks: tracks}, nil)
	if a.pl.Playing() || playsNow(a) != -2 {
		t.Fatal("late playlist undid the pause")
	}
	a.playCard(second)
	if !a.pl.Playing() || playsNow(a) != -1 || a.cardCurrent(first) {
		t.Fatal("a different playlist toggled the old queue")
	}
	a.pl.PlayQueue([]music.Track{missing(t, -3)}, 0)
	a.playCard(second)
	if !a.pl.Playing() || playsNow(a) != -1 {
		t.Fatal("the old card controlled a replacement queue")
	}
}

// Loading the rest of a playlist after a pause must leave the card in control.
func TestPlaylistCardAppendWhilePaused(t *testing.T) {
	a := newTestApp()
	ref := neteaseRef(7)
	target := route{page: pagePlaylist, ref: ref}
	a.playlists[ref] = &music.Playlist{ID: ref.ID, Tracks: []music.Track{missing(t, -1)}}
	a.playCard(target)
	a.playCard(target)
	a.pl.AppendQueue([]music.Track{missing(t, -2)})
	a.playCard(target)
	if !a.pl.Playing() || playsNow(a) != -1 || len(a.pl.Queue()) != 2 {
		t.Fatal("resuming the card lost songs added while paused")
	}
}

// The first and last song alone cannot identify a queue without a known source.
func TestPlaylistCardDifferentMiddle(t *testing.T) {
	a := newTestApp()
	ref := neteaseRef(7)
	first, last := missing(t, -1), missing(t, -3)
	a.playlists[ref] = &music.Playlist{ID: ref.ID, Tracks: []music.Track{first, missing(t, -2), last}}
	a.pl.PlayQueue([]music.Track{first, missing(t, -4), last}, 1)
	a.playCard(route{page: pagePlaylist, ref: ref})
	if !a.pl.Playing() || playsNow(a) != -1 || trackNum(&a.pl.Queue()[1]) != -2 {
		t.Fatal("another queue with the same first and last songs was paused")
	}
}

// A podcast and a playlist with the same ID have independent playback controls.
func TestPodcastCardPauseResume(t *testing.T) {
	a := newTestApp()
	ref := neteaseRef(9)
	target := route{page: pagePodcast, ref: ref}
	d := testPodcast(fixtureShow(music.Show{ID: ref.ID}), []music.Track{missing(t, -1), missing(t, -2)})
	d.countedAt = time.Now()
	a.podcasts[ref] = d
	a.playCard(target)
	a.pl.Jump(1)
	for _, playing := range []bool{false, true} {
		a.playCard(target)
		if a.pl.Playing() != playing || playsNow(a) != -2 || a.cardCurrent(route{page: pagePlaylist, ref: ref}) {
			t.Fatalf("playing=%v episode=%d", a.pl.Playing(), playsNow(a))
		}
	}
}
