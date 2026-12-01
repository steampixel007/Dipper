package main

import (
	"fmt"
	"image/color"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestUIEpisodeLibraryListsAndPlaysEpisodes(t *testing.T) {
	s := uiFixture(t, "episodes")
	s.LibraryID = s.Subscriptions[0].ID
	s.Downloads[0].Episode = "02"
	s.Downloads[2].Episode = "05"
	s.Downloads[1].Failed = true
	s.Downloads[1].Error = "连接超时，请重试"
	played := make(chan string, 1)
	engine := &playTestEngine{files: []string{filepath.Join(s.Root, "星海旅记", "episode.mkv")}}
	s.Engine = engine
	s.PlayFile = func(path string) error { played <- path; return nil }
	updates := make(chan func(), 4)
	s.Update = func(fn func()) { updates <- fn }
	tt := ui.NewTester(s.view, 1320, 860)
	uiRequireText(t, tt, "第 2 集", "第 5 集", "已完成", "失败")
	if tt.HasText("播放 " + s.Downloads[1].ID) {
		t.Fatal("a failed download offers play")
	}
	episode02, ok := tt.Find("第 2 集")
	if !ok {
		t.Fatal("missing the 第 2 集 row")
	}
	episode05, ok := tt.Find("第 5 集")
	if !ok {
		t.Fatal("missing the 第 5 集 row")
	}
	if episode05.Y < episode02.Y {
		t.Fatalf("episodes are not ordered by number: 02 at %.0f, 05 at %.0f", episode02.Y, episode05.Y)
	}

	uiClick(t, tt, "播放 "+s.Downloads[2].ID)
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	var path string
	opened := false
	for !opened {
		select {
		case path = <-played:
			opened = true
		case fn := <-updates:
			fn()
		case <-deadline.C:
			t.Fatal("the episode library play button did not open a file")
		}
	}
	if path != filepath.Join(s.Root, "星海旅记", "episode.mkv") {
		t.Fatalf("played %q, want the downloaded episode", path)
	}
}

func TestUIEpisodeLibraryEmptyOffersTheResourceView(t *testing.T) {
	s := uiFixture(t, "episodes")
	s.LibraryID = s.Subscriptions[0].ID
	s.Downloads = nil
	tt := ui.NewTester(s.view, 1320, 860)
	uiRequireText(t, tt, "还没有下载完成的剧集")
	uiClick(t, tt, "查看资源")
	if s.Page != "detail" || !s.ViewResources || !s.Backfill {
		t.Fatalf("empty library state: page=%q view=%v backfill=%v", s.Page, s.ViewResources, s.Backfill)
	}
}

func TestUIEpisodeLibraryKeepsPlaybackBesideEpisodeDetails(t *testing.T) {
	for _, viewport := range []struct {
		name          string
		width, height int
	}{
		{"normal", 1320, 860},
		{"minimum-width", 1040, 860},
		{"minimum-height", 1320, 720},
		{"minimum-window", 1040, 720},
	} {
		for _, appearance := range []string{appearanceLight, appearanceDark} {
			t.Run(viewport.name+"/"+appearance, func(t *testing.T) {
				s := uiFixture(t, "episodes")
				s.LibraryID = s.Subscriptions[0].ID
				s.Appearance = appearance
				episode := s.Downloads[2]
				episode.Episode = "05"
				s.Downloads = []Download{episode}
				tester := ui.NewTester(s.view, viewport.width, viewport.height)
				for _, scale := range []float32{1, 2} {
					tester.SetPreferences(ui.Preferences{TextScale: scale, ReduceMotion: true})
					label, labelFound := tester.Find("第 5 集")
					title, titleFound := tester.Find(episode.Title)
					play, playFound := tester.Find("播放 " + episode.ID)
					if !labelFound || !titleFound || !playFound {
						t.Fatalf("text scale %.1f: missing episode details or playback", scale)
					}
					if play.X <= label.X || play.Y >= title.Y+title.H || play.Y+play.H <= label.Y {
						t.Errorf("text scale %.1f: playback is detached from the episode details: episode=%+v title=%+v play=%+v", scale, label, title, play)
					}
					if play.H < 40 || play.X+play.W > float32(viewport.width) || play.Y+play.H > float32(viewport.height) {
						t.Errorf("text scale %.1f: playback target is too small or outside the window: %+v", scale, play)
					}
				}
			})
		}
	}
}

func TestUIEpisodeLibraryPlayButtonsStayConsistentAtRestAndElevateOnHover(t *testing.T) {
	for _, appearance := range []string{appearanceLight, appearanceDark} {
		t.Run(appearance, func(t *testing.T) {
			s := uiFixture(t, "episodes")
			s.LibraryID = s.Subscriptions[0].ID
			s.Appearance = appearance
			s.ReduceEffects = true
			folder := s.Downloads[0].Folder
			ep2File := filepath.Join(folder, "ep02.mkv")
			s.Engine = &playTestEngine{files: []string{ep2File}}
			openedFolder := ""
			s.OpenFolder = func(path string) { openedFolder = path }
			revealedFile := ""
			s.RevealFile = func(path string) { revealedFile = path }
			updates := make(chan func(), 4)
			s.Update = func(fn func()) { updates <- fn }
			s.Downloads = []Download{
				{ID: "ep-01", AnimeID: s.AnimeID, Episode: "01", Title: "[回归测试组甲] 星海旅记 - 01 [1080p][简日内嵌].mkv", Folder: folder, MB: 420, Progress: 1},
				{ID: "ep-02", AnimeID: s.AnimeID, Episode: "02", Title: "[回归测试组甲] 星海旅记 - 02 [1080p][简日内嵌].mkv", Folder: folder, MB: 428, Progress: 1},
				{ID: "ep-03", AnimeID: s.AnimeID, Episode: "03", Title: "[回归测试组甲] 星海旅记 - 03 [1080p][简日内嵌].mkv", Folder: folder, MB: 415, Progress: 1},
				{ID: "ep-04", AnimeID: s.AnimeID, Episode: "04", Title: "[回归测试组甲] 星海旅记 - 04 [1080p][简日内嵌].mkv", Folder: folder, MB: 432, Progress: 1},
			}
			pal := lightPalette
			if appearance == appearanceDark {
				pal = darkPalette
			}
			tt := ui.NewTester(s.view, 1320, 860)
			tt.SetPreferences(ui.Preferences{ReduceMotion: true})
			tt.Advance(200 * time.Millisecond)

			// Hero offers a single direct 打开文件夹 action, while episode rows keep only 管理 + 播放.
			heroFolder := requireLayoutBound(t, tt, "打开文件夹", 1320, 860)
			if heroFolder.W <= 70 {
				t.Fatalf("hero folder action looks icon-only (width=%.1f), want labeled button", heroFolder.W)
			}
			if _, ok := tt.Find("打开文件夹 ep-02"); ok {
				t.Fatal("episode row must not repeat per-row 打开文件夹 button; folder access belongs in hero and 管理 menu")
			}

			play1 := requireLayoutBound(t, tt, "播放 ep-01", 1320, 860)
			play2 := requireLayoutBound(t, tt, "播放 ep-02", 1320, 860)
			if play1.W != play2.W || play1.H != play2.H {
				t.Fatalf("resting play buttons have mismatched sizes: ep1=%+v ep2=%+v", play1, play2)
			}
			if play1.X != play2.X {
				t.Fatalf("resting play buttons are not aligned: ep1.X=%.1f ep2.X=%.1f", play1.X, play2.X)
			}

			sampleFill := func(frame *ui.Tester, rect ui.Rect) color.NRGBA {
				img := frame.Image()
				return color.NRGBAModel.Convert(img.At(int(rect.X+6), int(rect.Y+6))).(color.NRGBA)
			}
			wantWash := color.NRGBA{R: pal.accentWash.R, G: pal.accentWash.G, B: pal.accentWash.B, A: 255}
			wantAccent := color.NRGBA{R: pal.accent.R, G: pal.accent.G, B: pal.accent.B, A: 255}
			fill1Rest := sampleFill(tt, play1)
			fill2Rest := sampleFill(tt, play2)
			if fill1Rest != fill2Rest || fill1Rest != wantWash {
				t.Fatalf("resting play button fills differ or do not use unified accentWash: ep1=%v ep2=%v want=%v", fill1Rest, fill2Rest, wantWash)
			}

			// Hover row 2's title: 管理 reveals cleanly with matching height,
			// while the play button stays consistent instead of flashing black on row pass.
			title2 := requireLayoutBound(t, tt, s.Downloads[1].Title, 1320, 860)
			tt.Move(title2.X+24, title2.Y+title2.H/2)
			tt.Advance(250 * time.Millisecond)

			if got := sampleFill(tt, play2); got != wantWash {
				t.Fatalf("row-title hover unexpectedly changed play button fill=%v, want unified %v", got, wantWash)
			}
			if got := sampleFill(tt, play1); got != wantWash {
				t.Fatalf("unhovered row play button changed to %v, want %v", got, wantWash)
			}

			manage2 := requireLayoutBound(t, tt, "剧集操作 ep-02", 1320, 860)
			if !slices.Contains(tt.Texts(), "管理") {
				t.Fatalf("hovered row must display clear 管理 label; texts=%q", tt.Texts())
			}
			if slices.Contains(tt.Texts(), "更多") {
				t.Fatalf("episode row still renders vague 更多 label; texts=%q", tt.Texts())
			}
			if manage2.H != play2.H {
				t.Fatalf("row action heights do not match: manage=%.1f play=%.1f", manage2.H, play2.H)
			}
			centerY := func(r ui.Rect) float32 { return r.Y + r.H/2 }
			if dy := centerY(manage2) - centerY(play2); dy < -1 || dy > 1 {
				t.Fatalf("manage button not vertically centered with play: manage=%+v play=%+v", manage2, play2)
			}

			// Hovering the play button directly elevates it to primary accent.
			tt.Move(play2.X+play2.W/2, play2.Y+play2.H/2)
			tt.Advance(250 * time.Millisecond)
			if got := sampleFill(tt, play2); got != wantAccent {
				t.Fatalf("hovered play button fill=%v, want primary accent %v", got, wantAccent)
			}

			if output := os.Getenv("DIPPER_VISUAL_EVIDENCE"); output != "" {
				if err := os.MkdirAll(output, 0755); err != nil {
					t.Fatal(err)
				}
				if err := writeUIScreen(filepath.Join(output, fmt.Sprintf("episode-hover-%s.png", appearance)), tt); err != nil {
					t.Fatal(err)
				}
			}

			// Clicking hero 打开文件夹 opens the series folder.
			uiClick(t, tt, "打开文件夹")
			if openedFolder != s.Subscriptions[0].Folder {
				t.Fatalf("hero folder button opened %q, want %q", openedFolder, s.Subscriptions[0].Folder)
			}

			// Opening 管理 menu shows 在文件夹中显示 and reveals that exact episode file,
			// and moving the pointer away never leaves play stuck accented.
			uiClick(t, tt, "剧集操作 ep-02")
			tt.Advance(250 * time.Millisecond)
			if output := os.Getenv("DIPPER_VISUAL_EVIDENCE"); output != "" {
				if err := writeUIScreen(filepath.Join(output, fmt.Sprintf("episode-menu-%s.png", appearance)), tt); err != nil {
					t.Fatal(err)
				}
			}
			if err := tt.ChooseMenuItem("在文件夹中显示"); err != nil {
				t.Fatal(err)
			}
			select {
			case fn := <-updates:
				fn()
			case <-time.After(5 * time.Second):
				t.Fatal("reveal episode file did not finish")
			}
			if revealedFile != ep2File {
				t.Fatalf("在文件夹中显示 revealed %q, want %q", revealedFile, ep2File)
			}
			tt.Move(80, 400)
			tt.Advance(300 * time.Millisecond)
			if got := sampleFill(tt, play2); got != wantWash {
				t.Fatalf("play button stayed stuck after using 管理 menu and leaving: fill=%v, want %v", got, wantWash)
			}
		})
	}
}

func TestUIEpisodeLibraryRevealFallsBackToFolder(t *testing.T) {
	s := uiFixture(t, "episodes")
	s.LibraryID = s.Subscriptions[0].ID
	s.Engine = &playTestEngine{files: nil}
	openedFolder := ""
	s.OpenFolder = func(path string) { openedFolder = path }
	revealed := ""
	s.RevealFile = func(path string) { revealed = path }
	updates := make(chan func(), 4)
	s.Update = func(fn func()) { updates <- fn }
	tt := ui.NewTester(s.view, 1320, 860)
	download := s.Downloads[2]

	uiClick(t, tt, "剧集操作 "+download.ID)
	if err := tt.ChooseMenuItem("在文件夹中显示"); err != nil {
		t.Fatal(err)
	}
	select {
	case fn := <-updates:
		fn()
	case <-time.After(5 * time.Second):
		t.Fatal("reveal fallback did not finish")
	}
	if revealed != "" {
		t.Fatalf("unexpected RevealFile(%q) when engine returned no files", revealed)
	}
	if openedFolder != download.Folder {
		t.Fatalf("reveal fallback opened %q, want %q", openedFolder, download.Folder)
	}
}
