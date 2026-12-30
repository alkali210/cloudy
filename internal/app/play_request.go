package app

import (
	"github.com/nya-owo/cloudy/internal/music"
)

// playRequest is what the listener asked to play before its songs had
// loaded: a radio, a playlist, a podcast, a song shared or looked up. It
// belongs to one login and to the last choice: whatever is asked for or
// chosen since, even the same thing again, takes its place.
type playRequest struct{ gen, choice, account int }

// requestPlay asks to play something still to load, instead of anything
// asked for before.
func (a *app) requestPlay() playRequest {
	a.playGen++
	a.radioStarting = ""
	return playRequest{a.playGen, a.pl.Choice(), a.accountGen}
}

// acceptPlay reports whether what req asked for, loaded now, is still what
// the listener wants to hear.
func (a *app) acceptPlay(req playRequest) bool {
	return req.gen == a.playGen && req.choice == a.pl.Choice() && req.account == a.accountGen
}

// playlistPlay is a playlist to play once it has loaded.
type playlistPlay struct {
	ref     music.Ref
	req     playRequest
	shuffle *bool // nil keeps the current mode, as on a playlist card
}

// A playlist card keeps the player's mode. The page has separate play and
// shuffle buttons. Only a streaming load can extend a partial queue later.
func (a *app) requestPlaylistPlay(ref music.Ref, shuffle *bool) {
	a.playlistPlay = &playlistPlay{ref: ref, req: a.requestPlay(), shuffle: shuffle}
	if a.loadingPl[ref] {
		return
	}
	if load := a.plLoads[ref]; load != nil {
		if !load.refresh {
			a.playWanted(ref)
		}
		return
	}
	if a.playlists[ref] != nil && !a.playlistHydrating(ref) {
		a.playWanted(ref)
		return
	}
	a.askPlaylist(ref)
}

// wantsPlaylist reports whether playlist ref is to play once it has loaded.
func (a *app) wantsPlaylist(ref music.Ref) bool {
	return a.playlistPlay != nil && a.playlistPlay.ref == ref
}

// playWanted plays playlist ref, loaded now, if the listener asked to and
// chose nothing else since.
func (a *app) playWanted(ref music.Ref) {
	if !a.wantsPlaylist(ref) {
		return
	}
	pl := a.playlists[ref]
	if pl == nil {
		return
	}
	if len(pl.Tracks) == 0 {
		// Keep the play request pending while background hydration may still
		// populate tracks after an empty first screen; drop it once loading ends.
		if a.plLoads[ref] == nil {
			a.playlistPlay = nil
		}
		return
	}
	want := a.playlistPlay
	a.playlistPlay = nil
	if a.acceptPlay(want.req) {
		if a.plIncomplete[ref] && a.plLoads[ref] == nil {
			a.toast = "歌单未加载完整，请重试"
			return
		}
		if a.togetherMultiBlockListPlay() {
			return
		}
		if want.shuffle != nil {
			a.playListMode(pl.Tracks, *want.shuffle)
		} else {
			a.pl.PlayQueue(pl.Tracks, firstPlayable(pl.Tracks))
		}
		a.attachPlaylistQueue(ref)
	}
}
