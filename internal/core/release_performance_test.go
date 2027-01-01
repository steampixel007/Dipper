//go:build !race

package core

import "testing"

func BenchmarkReleaseCorpus(b *testing.B) {
	releases := readReleaseCorpus(b)
	b.ReportAllocs()
	for b.Loop() {
		for _, release := range releases {
			ParseReleaseVersion(release.title)
			ReleaseTags(release.title)
			ParseEpisode(release.title)
		}
	}
}

// Race instrumentation randomly discards pooled regexp machines.
func TestReleaseVersionAvoidsAbsentFields(t *testing.T) {
	title := "[字幕组] 星海旅记 - 03 [1080p][简日内嵌][HEVC][MKV]"
	want := ReleaseVersion{Height: 1080, Language: SubtitleSimplified | SubtitleJapanese, Subtitles: "内嵌", Video: "HEVC", Container: "MKV"}
	allocs := testing.AllocsPerRun(20, func() {
		if got := ParseReleaseVersion(title); got != want {
			t.Fatalf("parsed version: %+v", got)
		}
	})
	if allocs > 8 {
		t.Fatalf("parsing a single resolution without audio or file size allocated %.0f times", allocs)
	}
}

func TestReleaseLanguageKeepsGBLabelWithoutSizeCopy(t *testing.T) {
	allocs := testing.AllocsPerRun(20, func() {
		if got := ParseReleaseVersion("[team] show - 09 [bd1080p][gb][mkv]"); got.Language != SubtitleSimplified || got.Source != "BD" {
			t.Fatalf("unexpected language or source: %+v", got)
		}
	})
	if allocs != 0 {
		t.Fatalf("a GB subtitle label without a file size allocated %.0f times", allocs)
	}
	for _, title := range []string{"[team] show - 09 [4.5GB]", "[team] show - 09 [720p] [2 GB]"} {
		if got := ParseReleaseVersion(title); got.Language != SubtitleUnknown {
			t.Fatalf("%q: a file size became a language: %+v", title, got)
		}
	}
}
