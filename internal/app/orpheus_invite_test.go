package app

import (
	"context"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/nya-owo/cloudy/internal/music"
	"github.com/nya-owo/cloudy/internal/together"
)

const orpheusInviteURL = "https://st.music.163.com/listen-together/share?inviterId=2&roomId=first"

// Stop at the first source call, before any account operation.
type inviteSource struct {
	music.Together
	link string
}

func (s *inviteSource) Parse(_ context.Context, link string) (music.Invitation, error) {
	s.link = link
	return music.Invitation{}, music.ErrUnavailable
}

func inviteTestApp(source *inviteSource) *app {
	a := newTestApp()
	a.profile = &music.Account{ID: "1", Name: "我"}
	a.together.s = together.New(source, a.profile.ID, time.Now)
	return a
}

// External links used to join immediately. Only a click may send the displayed
// invitation to the source, even if a second link arrives before the click.
func TestOrpheusInviteConfirmation(t *testing.T) {
	old := readClipboardText
	defer func() { readClipboardText = old }()
	readClipboardText = func() (string, error) {
		t.Error("opening an external link read the clipboard")
		return "https://163cn.tv/clipboard", nil
	}
	source := new(inviteSource)
	a := inviteTestApp(source)
	tt := ui.NewTester(a.view, 1100, 720)
	defer tt.Close()
	offer := func(link string) {
		a.applyOrpheusTarget(orpheusTarget{kind: orpheusTogether, rawURL: link})
		settle(tt)
		if !a.together.open || a.together.in || a.together.busy != "" || tt.Focused("加入") {
			t.Fatal("invitation did not wait for explicit confirmation")
		}
	}
	offer("https://163cn.tv/declined")
	if err := tt.Click("取消"); err != nil {
		t.Fatal(err)
	}
	settle(tt)
	if a.together.open || a.together.busy != "" {
		t.Fatal("cancel did not dismiss the invitation without joining")
	}
	offer(orpheusInviteURL)
	offer("https://163cn.tv/replacement")
	ran := make(chan func(), 1)
	a.testMain = func(fn func()) { ran <- fn }
	if err := tt.Click("加入"); err != nil {
		t.Fatal(err)
	}
	if a.together.busy != "join" {
		t.Fatal("confirmation did not start a join")
	}
	drainNextMain(t, ran)
	if source.link != orpheusInviteURL {
		t.Fatalf("confirmed %q, want %q", source.link, orpheusInviteURL)
	}
}

// Unsupported invitations must not open a join prompt or disturb a room.
func TestOrpheusInviteUnavailable(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(*app)
	}{
		{"signed out", func(a *app) { a.profile = nil }},
		{"other source", func(a *app) {
			other := "other"
			mainSource.Store(&other)
		}},
		{"no rooms", func(a *app) { a.together.s = nil }},
		{"multi only", func(a *app) {
			a.together.s = nil
			a.together.ms = together.NewMulti(nil, "1", time.Now)
		}},
		{"already listening", func(a *app) { a.together.in = true }},
		{"creating room", func(a *app) { a.together.busy = "create" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			defer mainSource.Store(mainSource.Load())
			a := inviteTestApp(new(inviteSource))
			tc.setup(a)
			in, busy := a.together.in, a.together.busy
			a.offerOrpheusInvite(orpheusInviteURL)
			if a.toast == "" || a.together.open || a.together.in != in || a.together.busy != busy {
				t.Fatal("unavailable invitation did not leave the listener in place with an explanation")
			}
		})
	}
}

// A two-person source can resolve a short link but cannot join a known multi-room.
func TestOrpheusInviteRoomType(t *testing.T) {
	a := inviteTestApp(new(inviteSource))
	a.offerOrpheusInvite("https://st.music.163.com/listen-together/multishare?roomId=multi")
	if a.together.open || a.together.busy != "" || a.toast == "" {
		t.Fatal("offered an unsupported multi-room")
	}
	a.offerOrpheusInvite("https://163cn.tv/short")
	if !a.together.open || a.together.busy != "" {
		t.Fatal("short link should wait for confirmation before resolution")
	}
}

// A link arriving over the clipboard card must not repurpose its Join button.
func TestOrpheusInvitePreservesClipboardOffer(t *testing.T) {
	a := inviteTestApp(new(inviteSource))
	const clip = "https://163cn.tv/clipboard"
	a.together.open, a.together.clip = true, clip
	a.offerOrpheusInvite(orpheusInviteURL)
	if !a.together.open || a.together.clip != clip || a.together.external != "" || a.toast == "" {
		t.Fatal("external invitation displaced the clipboard invitation without warning")
	}
}

// With NM_FRAMES set, save the external invitation in both appearances.
func TestOrpheusInviteFrames(t *testing.T) {
	dir := os.Getenv("NM_FRAMES")
	if dir == "" {
		t.Skip("set NM_FRAMES to a directory to save frames")
	}
	for _, theme := range []string{"light", "dark"} {
		a := inviteTestApp(new(inviteSource))
		a.settings = defaultSettings()
		a.offerOrpheusInvite(orpheusInviteURL)
		tt := ui.NewTester(a.view, 1100, 720)
		tt.SetDark(theme == "dark")
		settle(tt)
		f, err := os.Create(filepath.Join(dir, "orpheus-invite-"+theme+".png"))
		if err != nil {
			t.Fatal(err)
		}
		err = png.Encode(f, tt.Image())
		f.Close()
		tt.Close()
		if err != nil {
			t.Fatal(err)
		}
	}
}
