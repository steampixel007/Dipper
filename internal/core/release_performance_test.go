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
	want := ReleaseVersion{Height: 1080, Language: SubtitleSimplified, Subtitles: "内嵌", Video: "HEVC", Container: "MKV"}
	allocs := testing.AllocsPerRun(20, func() {
		if got := ParseReleaseVersion(title); got != want {
			t.Fatalf("parsed version: %+v", got)
		}
	})
	if allocs > 8 {
		t.Fatalf("parsing a single resolution without audio or file size allocated %.0f times", allocs)
	}
}
