package app

import (
	"testing"
	"time"

	"github.com/nya-owo/cloudy/internal/audio"
	"github.com/nya-owo/cloudy/internal/music"
)

// The output can advance across a line boundary as it fades out. Neither
// the current line nor its word sweep should follow it after a pause.
func TestLyricPauseIgnoresFadeOut(t *testing.T) {
	a := newTestApp()
	a.pl.Cue([]music.Track{fixtureTrack(1, music.Track{Duration: 60000})})
	out := audio.NewPlayer(&silence{})
	defer out.Close()
	out.SetVolume(0)
	a.pl.Attach(out)
	now := time.Unix(1000, 0)
	check := func(want time.Duration) {
		t.Helper()
		now = now.Add(300 * time.Millisecond)
		if line, word := a.lyricPos(), a.lyricNow(now, a.pl); line != want || word != want {
			t.Fatalf("line at %v, word at %v, want both at %v", line, word, want)
		}
	}
	const pause = 1900 * time.Millisecond
	out.Seek(pause)
	check(pause)
	a.pl.TogglePlay()
	// Move just the audio clock, without a user seek or a wall-clock wait.
	out.Seek(pause + 300*time.Millisecond)
	check(pause)
	a.pl.Seek(pause + 50*time.Millisecond)
	check(pause + 50*time.Millisecond)
	a.pl.TogglePlay()
	out.Pause()
	out.Seek(3 * time.Second)
	check(3 * time.Second)
}

// Seeked to the start of a line, the player's position stands still a while
// before the output goes: the clock waits for it rather than running ahead
// and snapping back each time it was 60 ms off, which stepped the singing
// back and forth (#551). Sent back further, as by a seek, it follows.
func TestLyricClockNeverStepsBackAfterASeek(t *testing.T) {
	var k lyricClock
	song := music.TrackKey{Ref: music.Ref{Source: "netease", ID: "1"}}
	now := time.Unix(1000, 0)
	frame := 16 * time.Millisecond
	at := 30 * time.Second
	last := k.read(now, at, song, true, 1)
	// 300 ms of the output not going yet, then going.
	for i := 1; i < 60; i++ {
		now = now.Add(frame)
		pos := at
		if gone := time.Duration(i)*frame - 300*time.Millisecond; gone > 0 {
			pos += gone
		}
		got := k.read(now, pos, song, true, 1)
		if got < last {
			t.Fatalf("frame %d: the lyrics went back from %v to %v", i, last, got)
		}
		if got-pos > 2*lyricClockJump {
			t.Fatalf("frame %d: %v ahead of the music at %v", i, got, pos)
		}
		last = got
	}
	// A seek back two seconds is followed at once.
	now = now.Add(frame)
	if got := k.read(now, last-2*time.Second, song, true, 1); got != last-2*time.Second {
		t.Fatalf("after a seek back: %v, want %v", got, last-2*time.Second)
	}
}
