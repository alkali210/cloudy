package app

import (
	"fmt"
	"slices"
	"strconv"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/nya-owo/cloudy/internal/music"
)

// Home top-area layout choices.
const (
	deckStyleCards    = "cards"
	deckStyleCalendar = "calendar"
)

var iconCalendar = strokeIcon(`<rect x="3" y="5" width="18" height="16" rx="2.5"/><path d="M8 3v4M16 3v4M3 10h18"/>`)

func (a *app) deckIsCards() bool {
	return a.settings.DeckStyle == deckStyleCards
}

// homeDeckView dispatches between the flat animated cards and the flip calendar.
func (a *app) homeDeckView(pages []deckPage) {
	by(a.deckIsCards, func(cards bool) {
		if cards {
			by(func() int { return a.motion }, func(int) { a.deckRichCards(pages) })
			return
		}
		a.deckCalendar(slices.Clone(pages))
	})
}

// deckStyleRow lets the listener switch between flat animated cards and the
// original flip calendar in Settings › 首页与侧栏.
func (a *app) deckStyleRow(k *settingsKit) {
	k.row("首页顶部样式", "切换首页顶部每日推荐、风格推荐、私人雷达、私人 FM 和听歌周报的展示方式", func() {
		k.pickIndex("deck-style", "首页顶部样式", func() int {
			if a.deckIsCards() {
				return 0
			}
			return 1
		}, func(i int) {
			if i == 0 {
				a.settings.DeckStyle = deckStyleCards
			} else {
				a.settings.DeckStyle = deckStyleCalendar
			}
			a.changed()
		}, "卡片", "台历")
	})
}

// homeHeading shows the greeting header, with a quiet on-page edit trigger on
// the right when the flat cards view is active.
func (a *app) homeHeading(ready bool) {
	ui.Row().Style(s.Align(s.End), s.Justify(s.SpaceBetween), s.Gap(16), s.Margin(0, 0, 18, 0)).Children(func() {
		ui.Column().Style(s.Gap(4), s.Grow(1), s.Shrink(1), s.MinWidth(0)).Children(func() {
			ui.Text(now(func() string {
				now := time.Now()
				return fmt.Sprintf("%d月%d日 %s", now.Month(), now.Day(), weekday(now))
			})).Style(s.FontSize(12), s.FontWeight(600), s.TextColor(pal.muted), s.LetterSpacing(0.4))
			ui.Text(now(a.hello)).Style(s.FontSize(30), s.FontWeight(700), s.LetterSpacing(-0.6))
		})
		// A hidden card can be the only one with data. Keep the editor
		// reachable so the listener can put it back.
		when(func() bool {
			return ready && a.deckIsCards() && (a.deck.editing || slices.ContainsFunc(deckAll, a.deckHas))
		}, a.deckCardsEditButton)
	})
}

// deckCardsEditButton opens the card editor below the greeting header.
func (a *app) deckCardsEditButton() {
	d := &a.deck
	btn := ui.ButtonBase().FocusRing(false).Label("编辑首页卡片").Tooltip("编辑首页卡片内容与顺序").Style(
		s.Height(28), s.PaddingX(10), s.Gap(5), s.Radius(999), s.Align(s.Center), s.Shrink(0),
		s.Margin(0, 0, 4, 0), turnColors, a.pressTo(0.96),
	)
	over := hovering(btn)
	open := func() bool { return d.editing }
	bg := inkTo(func() s.Color {
		if open() {
			return a.pal.press
		}
		if over.Get() {
			return a.pal.hover
		}
		return s.Transparent
	}, motionHover)
	btn.Style(s.Background(bg.Get), s.TextColor(now(func() s.Color {
		if open() || over.Get() {
			return a.pal.text
		}
		return a.pal.muted
	})))
	btn.OnClick(func() {
		switch {
		case d.editing:
			d.editing = false
		case !a.growJustShut("deck-edit"):
			d.editing = true
		}
	})
	btn.Children(func() {
		ui.Icon(iconSettings).Style(square(13))
		ui.Text("编辑").Style(s.FontSize(12.5), s.FontWeight(550), s.SingleLine(true))
	})
	a.deckEditPane(btn)
}

type flatDeckItem struct {
	pg      deckPage
	title   func() string
	sub     func() string
	cover   func() string
	playing func() bool
	open    func()
	play    func()
}

func (a *app) flatDeckItemOf(pg deckPage) flatDeckItem {
	switch pg {
	case deckDaily:
		return flatDeckItem{
			pg:    pg,
			title: just("每日推荐"),
			sub: func() string {
				if len(a.daily) == 0 {
					return "每天 6:00 更新"
				}
				return dailyArtists(a.daily)
			},
			cover: func() string { return a.deckCover(deckDaily) },
			playing: func() bool {
				_, playing := a.dailyPlaying()
				return playing
			},
			open: func() { a.open(route{page: pageDaily}) },
			play: func() {
				if ours, _ := a.dailyPlaying(); ours {
					a.toggleCardPlayback()
					return
				}
				if len(a.daily) > 0 {
					a.playList(a.daily, false)
				}
			},
		}
	case deckStyle:
		return flatDeckItem{
			pg:    pg,
			title: just("风格推荐"),
			sub: func() string {
				if name := styleNames(a.style.songs.Picked); name != "" {
					return name
				}
				return "按喜欢的风格挑选"
			},
			cover: func() string { return a.deckCover(deckStyle) },
			playing: func() bool {
				return a.queueIs(a.style.songs.Tracks) && a.pl.Playing()
			},
			open: func() { a.open(route{page: pageStyle}) },
			play: func() {
				songs := a.style.songs.Tracks
				if a.queueIs(songs) {
					a.toggleCardPlayback()
					return
				}
				if len(songs) > 0 {
					a.playList(songs, false)
				}
			},
		}
	case deckRadar:
		r := radars[0]
		target := route{page: pagePlaylist, ref: accountRef(r.id)}
		return flatDeckItem{
			pg:    pg,
			title: just("私人雷达"),
			sub: func() string {
				if t := radarTitle(r, a.radar.lists[r.id]); t != "" {
					return t
				}
				return "根据听歌口味每天更新"
			},
			cover:   func() string { return a.radarCover(r) },
			playing: func() bool { return a.pl.Playing() && a.cardCurrent(target) },
			open:    func() { a.open(target) },
			play:    func() { a.playCard(target) },
		}
	case deckFM:
		return flatDeckItem{
			pg:    pg,
			title: just("私人 FM"),
			sub: func() string {
				if tr := a.fmPlaying(); tr != nil {
					if artist := tr.ArtistNames(); artist != "" {
						return tr.Name + " · " + artist
					}
					return tr.Name
				}
				return "随心听，不停推荐"
			},
			cover: func() string { return a.deckCover(deckFM) },
			playing: func() bool {
				return a.fmPlaying() != nil && a.pl.Playing()
			},
			open: func() { a.open(route{page: pageFM}) },
			play: func() {
				if a.fmPlaying() != nil {
					a.toggleCardPlayback()
					return
				}
				a.playFM()
			},
		}
	default: // deckWeek
		return flatDeckItem{
			pg:    pg,
			title: just("听歌周报"),
			sub: func() string {
				r, current := a.deckWeekReport(time.Now())
				return pick2(current, "本周", "上周") + "常听 " + strconv.Itoa(len(r.songs)) + " 首"
			},
			cover: func() string { return a.deckCover(deckWeek) },
			playing: func() bool {
				r, _ := a.deckWeekReport(time.Now())
				return a.queueIs(a.weekTracks(r)) && a.pl.Playing()
			},
			open: func() { a.openDeckWeek(a.deckWeekReport(time.Now())) },
			play: func() {
				r, _ := a.deckWeekReport(time.Now())
				tracks := a.ledgerTracks(a.weekTracks(r))
				if a.queueIs(tracks) {
					a.toggleCardPlayback()
					return
				}
				if len(tracks) > 0 {
					a.playList(tracks, false)
				}
			},
		}
	}
}

// deckReveal keeps the same controls available at every motion level.
func (a *app) deckReveal(show func() bool, hidden, shown s.Attr) s.Attr {
	opacity := s.Of(s.Opacity(0), s.When(show, s.Opacity(1)))
	switch a.motion {
	case motionOff:
		return opacity
	case motionLite:
		return s.Of(opacity, ui.Animate(&ui.Transition{Opacity: true, Animation: motionFade}))
	}
	return s.Of(opacity, hidden, s.When(show, shown),
		ui.Animate(&ui.Transition{Pose: true, Opacity: true, Animation: motionPress}))
}

// drawDeckSurface paints Cloudy's cover-tinted backdrop at any corner radius
// on the four-corner scale (14 or 20), with soft outside-clip ambient glow
// and optional sheen sweep.
func drawDeckSurface(p *ui.Painter, r ui.Rect, radius float32, blurred *ui.Bitmap, deep, rich, glow s.Color, glows bool, cx, lit, sweep float32) {
	p.Clip(r, radius, func() {
		p.FillGradient(r, ui.LinearGradient{Angle: 120, Oklab: true, Stops: []ui.GradientStop{
			{Color: rich, At: 0}, {Color: deep, At: 0.85},
		}}, 0)
		if blurred != nil {
			p.ImageRegion(blurred, ui.Rect{W: 48, H: 48}, coverRect(r, 48, 48), ui.ImageOptions{Tint: white.Alpha(0.11)})
		}
		p.FillGradient(r, ui.LinearGradient{Angle: 180, Stops: []ui.GradientStop{
			{Color: deep.Alpha(0), At: 0.3}, {Color: deep.Alpha(0.72), At: 1},
		}}, 0)
		if glows {
			// Cast glow from just outside the clipped top edge so only its
			// soft blurred halo enters the card, never the punched caster.
			p.Shadow(ui.Rect{X: cx - r.W*0.28, Y: r.Y - 68, W: r.W * 0.56, H: 44}, 22, 0, 0, 110+30*lit, 24+8*lit, glow.Alpha(0.32+0.16*lit))
			p.Shadow(ui.Rect{X: r.X + r.W*0.2, Y: r.Y - 76, W: r.W * 0.6, H: 40}, 20, 0, 0, 100, 0, white.Alpha(0.07+0.05*lit))
		}
		if sweep > 0 && sweep < 1 {
			at := -0.25 + 1.5*sweep
			p.FillGradient(r, ui.LinearGradient{Angle: 110, Stops: []ui.GradientStop{
				{Color: white.Alpha(0), At: clamp01(at - 0.14)},
				{Color: white.Alpha(0.14 * (1 - sweep*0.5)), At: clamp01(at)},
				{Color: white.Alpha(0), At: clamp01(at + 0.14)},
			}}, 0)
		}
	})
	p.Border(r, white.Alpha(0.1+0.1*lit), 1, radius)
}

func (a *app) deckShades(cover func() string) (art func() *artwork, deep, rich, glow *ui.AnimatedColor) {
	art = now(func() *artwork {
		if url := cover(); url != "" {
			return a.art.get(sizedImage(url, 600), true)
		}
		return nil
	})
	fade := ui.Animation{Duration: 600 * time.Millisecond}
	if a.motion == motionOff {
		fade.Duration = time.Nanosecond
	}
	shade := func(i int) *ui.AnimatedColor {
		return inkTo(func() s.Color {
			var three [3]s.Color
			three[0], three[1], three[2] = deckColors(art(), a.pageTone())
			return three[i]
		}, fade)
	}
	return art, shade(0), shade(1), shade(2)
}

// deckRichCards lays out the home page's top picks as a flat row of 1:1 poster
// cards aligned with「今日为你推荐」, preserving Cloudy's vinyl spin, cover
// fan spread, sheen sweep, inline FM controls, and 7-day listening bars inside
// each card without size expansion or occlusion.
func (a *app) deckRichCards(pages []deckPage) {
	cols := now(func() int {
		inner := a.pageWidth() - 2*pagePad
		n := len(pages)
		base := max(2, int((inner+20)/(168+20)))
		if inner >= 760 {
			return max(n, min(5, base))
		}
		return max(2, min(n, int((inner+20)/(150+20))))
	})
	compact := func() bool {
		c := cols()
		inner := a.pageWidth() - 2*pagePad
		cardW := (inner - 20*float32(c-1)) / float32(c)
		return cardW < 162
	}
	grid(cols).Style(s.GapX(20), s.GapY(20)).Children(func() {
		for _, pg := range pages {
			a.deckRichCard(pg, compact)
		}
	})
}

// deckFlightTag names the cover-flight slot for deck cards whose target page
// uses headCover/landCover; daily, FM and week have no header cover flight.
func deckFlightTag(pg deckPage) string {
	switch pg {
	case deckStyle:
		return "deck-style"
	case deckRadar:
		return "deck-radar"
	}
	return ""
}

func (a *app) deckRichCard(pg deckPage, compact func() bool) {
	it := a.flatDeckItemOf(pg)
	card := ui.ButtonBase().Style(s.Direction(s.Vertical), s.Gap(10), s.Align(s.Stretch), s.Justify(s.Start)).FocusRing(false).Label(it.title())
	a.cardIn(card)
	hovered := a.hoverOr(card)
	active := func() bool { return a.motion == motionFull && hovered() }
	art, deep, rich, glow := a.deckShades(it.cover)
	lift := easedOn(active, ui.Snappy)
	sweep := a.deckSweep(active)

	var flightFrom func() ui.Rect
	card.Children(func() {
		a.cardArt(card, active, -5, func() {
			bg := ui.Box().Style(fills, s.Radius(14), s.TextColor(white)).PassThrough(true)
			bg.Draw(func(p *ui.Painter, r ui.Rect) {
				drawDeckSurface(p, r, 14, backdrop(art()), deep.Get(), rich.Get(), glow.Get(), pg != deckWeek, r.X+r.W*0.58, lift.Get(), sweep.Get())
			})
			redrawn(bg, func() {
				backdrop(art())
				deep.Get()
				rich.Get()
				glow.Get()
				lift.Get()
				sweep.Get()
			})

			// Card-specific authentic mini animation inside the 1:1 square.
			stage := ui.Box().Style(fills, s.Radius(14), s.Overflow(s.Clip), s.TextColor(white))
			stage.Children(func() {
				switch pg {
				case deckDaily:
					a.richDailyVisual(active, compact)
				case deckStyle:
					flightFrom = a.richStyleVisual(hovered, active, compact)
				case deckRadar:
					flightFrom = a.richRadarVisual(active, compact)
				case deckFM:
					a.richFMVisual(hovered, active, compact)
				case deckWeek:
					a.richWeekVisual(active, compact)
				}
			})

			// Floating play/pause circle (FM has its own inline control pill).
			if pg != deckFM {
				a.cardPlayButton(hovered, it.playing, 36, it.play)
			}
		})
		ui.Text(now(it.title)).Style(cardName)
		ui.Text(now(it.sub)).Style(s.FontSize(12), s.TextColor(pal.muted), s.SingleLine(true), s.Margin(-6, 0, 0, 0))
	})
	card.OnClick(func() {
		if tag := deckFlightTag(pg); tag != "" && flightFrom != nil {
			if url, from := it.cover(), flightFrom(); url != "" && from.W > 0 {
				a.flyFromTag(url, from, 14, tag)
			}
		}
		it.open()
	})
}

// richDailyVisual shows a mini sleeve with a spinning vinyl record sliding out
// on hover or while playing, plus the date pill.
func (a *app) richDailyVisual(active, compact func() bool) {
	ours := now(func() bool { o, _ := a.dailyPlaying(); return o })
	playing := now(func() bool { _, p := a.dailyPlaying(); return p })
	out := eased(func() float32 {
		switch {
		case a.motion != motionFull:
			return 0.22
		case ours():
			return 1
		case active():
			return 0.72
		}
		return 0.22
	}, ui.Animation{Spring: ui.SpringOptions{Duration: 620 * time.Millisecond, Bounce: 0.22}})
	turn := now(func() float64 {
		switch {
		case a.motion != motionFull:
			return 0
		case playing():
			return 1
		case active():
			return 0.16
		}
		return 0
	})
	cover := func() string { return a.deckCover(deckDaily) }
	labelBmp := now(func() *ui.Bitmap { return bitmap(a.art.get(sizedImage(cover(), 240), false)) })

	// Date pill at top-left.
	d := time.Now()
	ui.Row().Style(s.Position(s.Absolute), s.Top(10), s.Left(10), s.Padding(3, 8), s.Radius(8), s.Gap(4), s.Align(s.Center),
		s.Background(s.RGBA(0, 0, 0, 0.34)), s.TextColor(white)).PassThrough(true).Children(func() {
		ui.Icon(iconCalendar).Style(square(11))
		ui.Text(fmt.Sprintf("%d/%d", d.Month(), d.Day())).Style(s.FontSize(11), s.FontWeight(600), s.FontFeatures("tnum"), s.SingleLine(true))
	})

	// Centered mini vinyl + cover sleeve.
	ui.Box().Style(fills, centered).PassThrough(true).Children(func() {
		by(compact, func(small bool) {
			sleeve, disc, boxW, baseL, travel := float32(100), float32(92), float32(148), float32(10), float32(30)
			if small {
				sleeve, disc, boxW, baseL, travel = 76, 70, 114, 6, 22
			}
			ui.Box().Style(s.Width(boxW), s.Height(sleeve), s.Margin(12, 0, 0, 0)).Children(func() {
				rec := ui.Box().Style(s.Position(s.Absolute), s.Top((sleeve-disc)/2),
					s.Left(func() float32 { return baseL + sleeve*0.18 + travel*out.Get() }),
					square(disc), s.Radius(999),
					s.Shadow(s.BoxShadow{Y: 6, Blur: 14, Spread: -4, Color: s.RGBA(0, 0, 0, 0.5)}))
				seen := inSight(rec)
				rec.Draw(func(p *ui.Painter, r ui.Rect) {
					spin := &a.dailySpin
					spin.to = turn()
					if a.motion != motionFull {
						spin.speed = 0
					} else if spin.step(p.Now(), spin.to) && seen.Peek() {
						p.AnimationFrame()
					}
					drawRecord(p, r, labelBmp(), float32(spin.angle))
				})
				redrawn(rec, func() {
					seen.Get()
					turn()
					labelBmp()
					playing()
				})

				ui.Box().Style(s.Position(s.Absolute), s.Left(baseL), s.Top(0), square(sleeve), s.Radius(14),
					s.Shadow(s.BoxShadow{Y: 10, Blur: 20, Spread: -6, Color: s.RGBA(0, 0, 0, 0.5)}),
					ui.LivePose(func() s.Transform {
						k := clamp01((out.Get() - 0.22) / 0.78)
						return s.Transform{Rotate: -2 * k, Y: -2 * k}
					})).Children(func() {
					a.coverFill(cover, 300, 14)
				})
			})
		})
	})
}

// richStyleVisual fans 3 style covers inside the 1:1 card on hover, with a
// subtle quick "换风格" button at top-right.
func (a *app) richStyleVisual(hovered, active, compact func() bool) func() ui.Rect {
	spread := easedOn(active, ui.Animation{Spring: ui.SpringOptions{Duration: 520 * time.Millisecond, Bounce: 0.25}})
	songs := func() []music.Track { return a.style.songs.Tracks }
	var front ui.Element

	// Subtle quick style-picker button at top-right on hover.
	picker := ui.ButtonBase().Label("换风格").Tooltip("换风格").FocusRing(false).Style(
		s.Position(s.Absolute), s.Top(10), s.Right(10), square(28), s.Radius(999), centered,
		s.Background(s.RGBA(0, 0, 0, 0.34)), s.TextColor(white),
		s.Opacity(0), s.When(hovered, s.Opacity(1)),
		s.Hover(s.Background(s.RGBA(0, 0, 0, 0.52))),
	)
	if a.motion != motionOff {
		picker.Style(ui.Animate(&ui.Transition{Opacity: true, Colors: true, Animation: motionHover}))
	}
	picker.OnClick(a.openStylePicker).Children(func() {
		ui.Icon(iconWand).Style(square(13))
	})

	ui.Box().Style(fills, centered).PassThrough(true).Children(func() {
		by(compact, func(small bool) {
			front = ui.Element{}
			frontSz, sideSz, boxW, boxH, x0, x1 := float32(98), float32(82), float32(160), float32(112), float32(22), float32(34)
			if small {
				frontSz, sideSz, boxW, boxH, x0, x1 = 76, 62, 122, 88, 16, 25
			}
			ui.Box().Style(s.Width(boxW), s.Height(boxH), s.Margin(6, 0, 0, 0)).Children(func() {
				by(func() int { return min(3, len(songs())) }, func(n int) {
					front = ui.Element{}
					for _, i := range []int{2, 1, 0} {
						if i >= n {
							continue
						}
						side := float32(0)
						if i == 1 {
							side = -1
						} else if i == 2 {
							side = 1
						}
						sz := frontSz
						if i > 0 {
							sz = sideSz
						}
						cov := ui.Box().Style(s.Position(s.Absolute), s.Left((boxW-sz)/2), s.Top((boxH-sz)/2), square(sz), s.Radius(14),
							s.Shadow(s.BoxShadow{Y: 8, Blur: 18, Spread: -6, Color: s.RGBA(0, 0, 0, 0.45)}),
							ui.LivePose(func() s.Transform {
								k := spread.Get()
								if i == 0 {
									return s.Transform{Y: -4 * k, Scale: 1 + 0.04*k}
								}
								return s.Transform{X: lerp(x0, x1, k) * side, Rotate: lerp(7, 13, k) * side, Y: lerp(4, 7, k)}
							}))
						if i > 0 {
							cov.Style(s.Opacity(0.88))
						}
						cov.Children(func() {
							a.coverFill(func() string {
								if list := songs(); i < len(list) {
									return list[i].Album.ImageURL
								}
								return ""
							}, 240, 14)
						})
						if i == 0 {
							front = cov
							a.landBackTag(cov, a.deckCover(deckStyle), "deck-style")
						}
					}
				})
			})
		})
	})
	return func() ui.Rect {
		if front.Valid() {
			return front.Bounds()
		}
		return ui.Rect{}
	}
}

// richRadarVisual highlights the main radar cover with sibling radar covers
// peeking behind and tilting gently on hover.
func (a *app) richRadarVisual(active, compact func() bool) func() ui.Rect {
	spread := easedOn(active, ui.Animation{Spring: ui.SpringOptions{Duration: 520 * time.Millisecond, Bounce: 0.25}})
	var mainEl ui.Element
	ui.Row().Style(s.Position(s.Absolute), s.Top(10), s.Left(10), s.Padding(3, 8), s.Radius(8), s.Gap(4), s.Align(s.Center),
		s.Background(s.RGBA(0, 0, 0, 0.32)), s.TextColor(white)).PassThrough(true).Children(func() {
		ui.Icon(iconRadar).Style(square(11))
		ui.Text("雷达").Style(s.FontSize(11), s.FontWeight(600), s.SingleLine(true))
	})
	ui.Box().Style(fills, centered).PassThrough(true).Children(func() {
		by(compact, func(small bool) {
			mainEl = ui.Element{}
			mainSz, miniSz, boxW, boxH, x0, x1 := float32(102), float32(76), float32(156), float32(112), float32(24), float32(34)
			if small {
				mainSz, miniSz, boxW, boxH, x0, x1 = 78, 58, 122, 88, 18, 25
			}
			ui.Box().Style(s.Width(boxW), s.Height(boxH), s.Margin(10, 0, 0, 0)).Children(func() {
				for idx, o := range radars[1:min(3, len(radars))] {
					side := float32(-1)
					if idx == 1 {
						side = 1
					}
					url := func() string { return a.radarCover(o) }
					ui.Box().Style(s.Position(s.Absolute), s.Left((boxW-miniSz)/2), s.Top((boxH-miniSz)/2+5), square(miniSz), s.Radius(14),
						s.Opacity(0.8), s.Shadow(s.BoxShadow{Y: 6, Blur: 14, Spread: -5, Color: s.RGBA(0, 0, 0, 0.4)}),
						ui.LivePose(func() s.Transform {
							k := spread.Get()
							return s.Transform{X: lerp(x0, x1, k) * side, Rotate: lerp(6, 10, k) * side}
						})).Children(func() {
						when(func() bool { return url() != "" }, func() { a.coverFill(url, 160, 14) }, func() {
							ui.Box().Style(fills, s.Radius(14), s.Background(white.Alpha(0.14)))
						})
					})
				}
				mainURL := func() string { return a.radarCover(radars[0]) }
				mainEl = ui.Box().Style(s.Position(s.Absolute), s.Left((boxW-mainSz)/2), s.Top((boxH-mainSz)/2), square(mainSz), s.Radius(14),
					s.Shadow(s.BoxShadow{Y: 10, Blur: 22, Spread: -6, Color: s.RGBA(0, 0, 0, 0.48)}),
					ui.LivePose(func() s.Transform {
						k := spread.Get()
						return s.Transform{Y: -4 * k, Scale: 1 + 0.04*k, Rotate: -1.5 * k}
					})).Children(func() {
					when(func() bool { return mainURL() != "" }, func() { a.coverFill(mainURL, 300, 14) }, func() {
						ui.Box().Style(fills, s.Radius(14), s.Background(white.Alpha(0.14)), centered).Children(func() {
							ui.Icon(iconRadar).Style(square(34), s.TextColor(white.Alpha(0.85)))
						})
					})
				})
				a.landBackTag(mainEl, mainURL(), "deck-radar")
			})
		})
	})
	return func() ui.Rect {
		if mainEl.Valid() {
			return mainEl.Bounds()
		}
		return ui.Rect{}
	}
}

// richFMVisual shows the FM artwork or radio emblem, and lifts a compact inline
// transport pill (start or play/pause, next, trash, like) along the bottom on hover.
func (a *app) richFMVisual(hovered, active, compact func() bool) {
	playing := func() bool { return a.fmPlaying() != nil && a.pl.Playing() }
	k := easedOn(active, ui.Snappy)
	cover := func() string { return a.deckCover(deckFM) }

	when(playing, func() {
		ui.Row().Style(s.Position(s.Absolute), s.Top(10), s.Left(10), s.Padding(3, 8), s.Radius(8), s.Gap(4), s.Align(s.Center),
			s.Background(pal.accent), s.TextColor(white)).PassThrough(true).Children(func() {
			ui.Text("播放中").Style(s.FontSize(10.5), s.FontWeight(600), s.SingleLine(true))
		})
	})

	ui.Box().Style(fills, centered).PassThrough(true).Children(func() {
		by(compact, func(small bool) {
			sz, iconSz := float32(94), float32(42)
			if small {
				sz, iconSz = 74, 34
			}
			ui.Box().Style(square(sz), s.Radius(14), s.Margin(0, 0, 14, 0),
				s.Shadow(s.BoxShadow{Y: 8, Blur: 18, Spread: -5, Color: s.RGBA(0, 0, 0, 0.4)}),
				ui.LivePose(func() s.Transform {
					v := k.Get()
					return s.Transform{Y: -4 * v, Scale: 1 + 0.03*v}
				})).Children(func() {
				when(func() bool { return cover() == "" }, func() {
					ui.Box().Style(fills, s.Radius(14), s.Background(white.Alpha(0.14)), centered).Children(func() {
						ui.Icon(iconRadio).Style(square(iconSz), s.TextColor(white.Alpha(0.9)))
					})
				}, func() { a.coverFill(cover, 240, 14) })
			})
		})
	})

	showBar := now(func() bool { return hovered() || a.fmPlaying() != nil })
	ui.Box().Style(
		s.Position(s.Absolute), s.Left(8), s.Right(8), s.Bottom(10), s.Height(36), centered,
		a.deckReveal(showBar, s.Y(6), s.Y(0)),
	).PassThrough(true).Children(func() {
		by(func() bool { return a.fmPlaying() != nil }, func(activeFM bool) {
			if !activeFM {
				ui.ButtonBase().Label("开始收听").FocusRing(false).Style(
					s.Height(32), s.Padding(0, 12), s.Radius(999), s.Gap(5), s.Align(s.Center), s.Justify(s.Center),
					s.Background(white), s.TextColor(s.Hex("#1d1d1f")),
					s.Shadow(s.BoxShadow{Y: 4, Blur: 12, Spread: -3, Color: s.RGBA(0, 0, 0, 0.35)}),
					a.pressTo(0.95),
				).OnClick(a.playFM).Children(func() {
					ui.Icon(iconPlay).Style(square(11), s.Margin(0, 0, 0, 1))
					ui.Text("开始收听").Style(s.FontSize(12), s.FontWeight(650), s.SingleLine(true))
				})
				return
			}
			ui.Row().Style(
				s.Height(34), s.Radius(999), s.Padding(0, 6), s.Gap(3), s.Align(s.Center), s.Justify(s.Center),
				s.Background(s.RGBA(18, 18, 22, 0.56)), s.TextColor(white),
			).Children(func() {
				btn := ui.ButtonBase().Label(now(func() string {
					if playing() {
						return "暂停"
					}
					return "播放"
				})).FocusRing(false).Style(square(26), s.Radius(999), centered, s.Background(white), s.TextColor(s.Hex("#1d1d1f"))).OnClick(func() {
					a.toggleCardPlayback()
				})
				btn.Children(func() { a.cardPlayIcon(playing, 12) })
				iconButton(iconNext, 15, white.Alpha(0.9), "下一首").Style(square(26)).OnClick(a.controlNext)
				when(func() bool { return a.profile != nil }, func() {
					iconButton(iconTrash, 14, white.Alpha(0.85), "不喜欢").Style(square(26)).OnClick(a.trashFM)
				})
				a.likeButton(a.fmPlaying, 15, white.Alpha(0.9))
			})
		})
	})
}

// richWeekVisual shows the week's listening total, top song mini cover, and a
// live 7-day bar chart that gently springs up on hover.
func (a *app) richWeekVisual(active, compact func() bool) {
	lift := easedOn(active, ui.Animation{Spring: ui.SpringOptions{Duration: 420 * time.Millisecond, Bounce: 0.25}})
	type data struct {
		r           *weekReport
		secs, today int
		days        [7]int
		small       bool
	}
	// NetEase's minutes can arrive after the ledger, without changing r.
	by(func() data {
		now := time.Now()
		r, current := a.deckWeekReport(now)
		k := data{r: r, today: -1, small: compact()}
		if current {
			k.today = weekdayOf(now)
		}
		if len(r.songs) > 0 {
			k.secs, k.days, _ = a.weekHeard(r)
		}
		return k
	}, func(k data) {
		r, today, days := k.r, k.today, k.days
		if len(r.songs) == 0 {
			return
		}
		a.ledgerTracks(a.weekTracks(r))
		most := max(1, slices.Max(days[:]))
		pad, numSz, covSz, barH, barGap := float32(12), float32(18), float32(40), float32(62), float32(6)
		if k.small {
			pad, numSz, covSz, barH, barGap = 10, 14.5, 30, 44, 4
		}
		ui.Column().Style(fills, s.Padding(pad, pad, pad+2, pad), s.Justify(s.SpaceBetween)).PassThrough(true).Children(func() {
			ui.Row().Style(s.Align(s.Start), s.Justify(s.SpaceBetween), s.Gap(6)).Children(func() {
				ui.Column().Style(s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Gap(2)).Children(func() {
					ui.Text(pick2(today >= 0, "本周听歌", "上周听歌")).Style(s.FontSize(10.5), s.FontWeight(600), s.TextColor(white.Alpha(0.68)), s.SingleLine(true))
					ui.Text(weekLength(k.secs)).Style(s.FontSize(numSz), s.FontWeight(800), s.FontFeatures("tnum"), s.SingleLine(true))
				})
				if r.songs[0].Track.Album.ImageURL != "" {
					ui.Box().Style(square(covSz), s.Shrink(0), s.Radius(8), s.Shadow(s.BoxShadow{Y: 4, Blur: 10, Spread: -3, Color: s.RGBA(0, 0, 0, 0.4)})).Children(func() {
						a.coverFill(func() string { return r.songs[0].Track.Album.ImageURL }, 120, 8)
					})
				}
			})
			ui.Column().Style(s.Gap(3)).Children(func() {
				ui.Row().Style(s.Height(barH), s.Gap(barGap), s.Align(s.End)).Children(func() {
					for i, n := range days {
						share := float32(n) / float32(most)
						future := today >= 0 && i > today
						fill := white.Alpha(0.5)
						if future {
							fill = white.Alpha(0.2)
						} else if i == today {
							fill = white.Alpha(0.95)
						}
						baseH := float32(3)
						if !future {
							baseH = max(5, (barH-4)*share)
						}
						ui.Box().Style(s.Grow(1), s.Basis(0), s.Height(barH), s.Align(s.Stretch), s.Justify(s.End)).Children(func() {
							ui.Box().Style(
								s.Height(func() float32 {
									if future {
										return 3
									}
									return min(barH, baseH*(0.92+0.12*lift.Get()))
								}),
								s.Radius(4), s.Background(fill),
							)
						})
					}
				})
				ui.Row().Style(s.Gap(barGap)).Children(func() {
					for i := range 7 {
						ui.Text(weekdays[i]).Style(s.Grow(1), s.Basis(0), s.FontSize(9.5), s.TextColor(white.Alpha(0.62)), s.TextAlign(s.Center))
					}
				})
			})
		})
	})
}
