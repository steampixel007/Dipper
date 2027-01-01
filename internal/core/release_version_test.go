package core

import (
	"bufio"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

type corpusRelease struct {
	anime, group, title string
}

func readReleaseCorpus(t testing.TB) []corpusRelease {
	t.Helper()
	file, err := os.Open("testdata/mikan-release-titles.tsv")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	var releases []corpusRelease
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		fields := strings.SplitN(scanner.Text(), "\t", 3)
		if len(fields) != 3 || fields[2] == "" {
			t.Fatalf("invalid corpus row %d", len(releases)+1)
		}
		releases = append(releases, corpusRelease{fields[0], fields[1], fields[2]})
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	return releases
}

func TestReleaseCorpusAnnotations(t *testing.T) {
	releases := readReleaseCorpus(t)
	both := SubtitleSimplified | SubtitleTraditional
	for _, test := range []struct {
		name, anime, group, excerpt string
		want                        ReleaseVersion
	}{
		{"size-and-telecine", "227", "534", "[CAM-RIP][TC][WEB-MP4/4.5GB]", ReleaseVersion{Container: "MP4", Source: "CAM"}},
		{"combined-bluray-resolution", "227", "605", "[BD1080P][日语无字]", ReleaseVersion{Height: 1080, Source: "BD", NoSubtitles: true, NoChineseSubtitles: true}},
		{"explicit-no-chinese", "227", "1231", "[IQIYI WebRip 2160p H265 Veryslow AAC][无中文字幕]", ReleaseVersion{Height: 2160, Source: "WEBRip", Video: "HEVC", Audio: "AAC", NoChineseSubtitles: true}},
		{"simplified-only", "227", "10", "1033-1035 太阁名人的将棋棋盘][HDTV][1080P][简体MP4]", ReleaseVersion{Height: 1080, Language: SubtitleSimplified, Source: "TV", Container: "MP4", Collection: true}},
		{"compact-bilingual", "227", "22", "[简日][HDRip][X264-AAC][720P][MP4]", ReleaseVersion{Height: 720, Language: SubtitleSimplified | SubtitleJapanese, Video: "AVC", Audio: "AAC", Container: "MP4", Source: "HDRip"}},
		{"mixed-files", "227", "161", "第116-117集 推理作家失踪事件][WEBRIP][简日双语MP4/繁日双语MP4/简繁日多语MKV][1080P]", ReleaseVersion{Height: 1080, Language: both | SubtitleJapanese, Source: "WEBRip", Ambiguous: true, Collection: true}},
		{"one-episode", "227", "466", "[BIG5][全1话][1280X720P]", ReleaseVersion{Height: 720, Language: SubtitleTraditional, Source: "BD", Container: "MP4"}},
		{"sources-and-reversed-codecs", "3298", "583", "[1080P][Baha][WEB-DL][AAC AVC][CHT][MP4]", ReleaseVersion{Height: 1080, Language: SubtitleTraditional, Source: "WEB-DL", Video: "AVC", Audio: "AAC", Container: "MP4"}},
		{"underscore-audio-and-revision", "3298", "622", "[x265_EAC3][简繁内封][v2]", ReleaseVersion{Language: both, Source: "WEBRip", Video: "HEVC", Audio: "EAC3", Subtitles: "内封"}},
		{"separated-scripts-and-audio-tracks", "3522", "202", "EP01~EP10", ReleaseVersion{Height: 1080, Language: both, Video: "AVC", Audio: "AAC+EAC3", Collection: true, SubtitleCodec: "SRT"}},
		{"single-episode-audio-tracks", "3522", "202", "EP12 END", ReleaseVersion{Height: 1080, Language: both, Video: "AVC", Audio: "AAC+EAC3", SubtitleCodec: "SRT"}},
		{"nonstandard-height", "3536", "34", "BIG5 AVC_aac 816p", ReleaseVersion{Height: 816, Language: SubtitleTraditional, Video: "AVC", Audio: "AAC"}},
		{"ambiguous-dual-resolution", "3640", "202", "[01-24][818P][820P][Bilibili][WEB-DL][AVC AAC][中文版&日语版]", ReleaseVersion{Height: 820, Ambiguous: true, Collection: true, Source: "WEB-DL", Video: "AVC", Audio: "AAC"}},
		{"external-subs", "3449", "370", "[01-12 合集][WebRip 1080p HEVC-10bit AAC][简繁外挂字幕]", ReleaseVersion{Height: 1080, Language: both, Video: "HEVC", Audio: "AAC", BitDepth: 10, Source: "WEBRip", Subtitles: "外挂", Collection: true}},
		{"script-order-reversed", "4071", "202", "(1080P 繁简中字 多国字幕)", ReleaseVersion{Height: 1080, Language: both}},
		{"channel-count-and-depth", "4120", "1257", "[Ma10p_2160p][x265_2eac3][日英双语-多国字幕]", ReleaseVersion{Height: 2160, Source: "WEBRip", Video: "HEVC", Audio: "EAC3", BitDepth: 10}},
	} {
		t.Run(test.name, func(t *testing.T) {
			count := 0
			for _, release := range releases {
				if release.anime != test.anime || release.group != test.group || !strings.Contains(release.title, test.excerpt) {
					continue
				}
				count++
				if got := ParseReleaseVersion(release.title); got != test.want {
					t.Fatalf("%q: got %+v, want %+v", release.title, got, test.want)
				}
			}
			if count == 0 {
				t.Fatal("annotated title missing from corpus")
			}
			t.Logf("%d matching titles", count)
		})
	}
}

func TestReleaseCorpusCoverage(t *testing.T) {
	type coverage struct {
		total, height, language, video, audio, container, source, uncertain int
	}
	add := func(counts *coverage, version ReleaseVersion) {
		counts.total++
		for _, field := range []struct {
			count *int
			known bool
		}{
			{&counts.height, version.Height > 0 && !version.Ambiguous},
			{&counts.language, version.Language != SubtitleUnknown},
			{&counts.video, version.Video != ""},
			{&counts.audio, version.Audio != ""},
			{&counts.container, version.Container != ""},
			{&counts.source, version.Source != ""},
			{&counts.uncertain, version.Ambiguous},
		} {
			if field.known {
				(*field.count)++
			}
		}
	}
	var overall, outsideConan coverage
	byAnime := map[string]*coverage{}
	groups := map[string]bool{}
	for _, release := range readReleaseCorpus(t) {
		version := ParseReleaseVersion(release.title)
		if byAnime[release.anime] == nil {
			byAnime[release.anime] = new(coverage)
		}
		add(byAnime[release.anime], version)
		add(&overall, version)
		if release.anime != "227" {
			add(&outsideConan, version)
		}
		groups[release.group] = true
	}
	var animeIDs []string
	for id := range byAnime {
		animeIDs = append(animeIDs, id)
	}
	slices.Sort(animeIDs)
	for _, id := range animeIDs {
		t.Logf("anime %s: %+v", id, *byAnime[id])
	}
	t.Logf("%d anime, %d groups, overall %+v, excluding anime 227 %+v", len(byAnime), len(groups), overall, outsideConan)
	if overall.total < 2500 || len(byAnime) < 18 || len(groups) < 55 {
		t.Fatal("corpus lost its source diversity")
	}
}

func TestReleaseCorpusSeasonEpisodes(t *testing.T) {
	seasonEpisode := regexp.MustCompile(`(?i)\bS\d{1,2}[\s._-]*E\s*P?\s*(\d{1,4}(?:\.\d+)?)`)
	count := 0
	for _, release := range readReleaseCorpus(t) {
		match := seasonEpisode.FindStringSubmatch(release.title)
		if match == nil {
			continue
		}
		count++
		number, err := strconv.ParseFloat(match[1], 64)
		if err != nil {
			t.Fatalf("%q: season episode %q: %v", release.title, match[1], err)
		}
		want := strconv.FormatFloat(number, 'f', -1, 64)
		if got := ParseEpisode(release.title); got != want {
			t.Errorf("ParseEpisode(%q) = %q, want %q", release.title, got, want)
		}
	}
	if count < 40 {
		t.Fatalf("corpus season episodes = %d, want at least 40", count)
	}
}

func TestReleaseVersionAudioAliases(t *testing.T) {
	for _, title := range []string{
		"[Group] Show - 01 [1080p AVC EAC3]",
		"[Group] Show - 01 [1080p AVC E-AC3]",
		"[Group] Show - 01 [1080p AVC E-AC-3]",
		"[Group] Show - 01 [1080p AVC DD+2.0]",
	} {
		if got := ParseReleaseVersion(title).Audio; got != "EAC3" {
			t.Errorf("ParseReleaseVersion(%q).Audio = %q, want EAC3", title, got)
		}
	}
	for _, test := range []struct {
		title string
		want  string
	}{
		{"[Group] Show - 01 [1080p AVC EAC3+AC3]", "EAC3+AC3"},
		{"[Group] Show - 01 [1080p AVC DDP2.0+AC3]", "EAC3+AC3"},
	} {
		if got := ParseReleaseVersion(test.title).Audio; got != test.want {
			t.Errorf("ParseReleaseVersion(%q).Audio = %q, want %q", test.title, got, test.want)
		}
	}
}

func TestReleaseVersionEpisodePrefixedCollections(t *testing.T) {
	for _, title := range []string{
		"[Group] Show - EP01~EP10 [1080p AVC AAC]",
		"[Group] Show - EP14-EP20 [1080p AVC AAC]",
	} {
		if !ParseReleaseVersion(title).Collection {
			t.Errorf("ParseReleaseVersion(%q).Collection = false, want true", title)
		}
	}
	if got := ParseReleaseVersion("[Group] Show - EP07 [1080p AVC AAC]").Collection; got {
		t.Error("single prefixed episode was classified as a collection")
	}
}

func TestReleaseContentDistinguishesIncludedPreviews(t *testing.T) {
	for _, title := range []string{
		"[银色子弹字幕组][名侦探柯南][数码重映第918集 迷你巡逻车女警大追踪][字幕仅重映片头及下集预告][TVRIP][简繁日多语MKV][1080P]",
		"[组] 第918話 [含下集預告]",
		"[组] 番剧 [918] 女王的天气预告",
	} {
		if got := ParseReleaseContent(title); got.Episode != "918" || !got.Automatic() {
			t.Errorf("%q lost its episode number: %+v", title, got)
		}
	}
	for _, title := range []string{
		"[组] 番剧 [918][预告]", "[组] 番剧 第918話預告片", "[组] 剧场版 [20][90s预告]",
		"[组] 番剧 [918][PV]", "[组] 番剧 [918] Trailer",
	} {
		if got := ParseReleaseContent(title); got.Label != "预告片" || got.Automatic() {
			t.Errorf("%q should be a standalone trailer: %+v", title, got)
		}
	}
}

func TestReleaseContentLabels(t *testing.T) {
	for _, tc := range []struct{ title, want string }{
		{"[组] 剧场版「星海旅记」[1080P]", "剧场版"},
		{"[组] 星海旅记【ＭＯＶＩＥ】", "剧场版正片"},
		{"[组] 星海旅记 [Movie][PV]", "预告片"},
		{"[组] 星海旅记 The Movie - Interview", "访谈"},
		{"[组] 星海旅记 [Movie] Behind The Scenes", "花絮"},
		{"[组] 劇場版「星海旅记」舞台挨拶", "舞台问候"},
		{"[组] 剧场版 星海旅记 [映像特典]", "特典"},
		{"[组] 星海旅记 [Movie]+[Extras]", "剧场版正片＋特典"},
		{"[组] 星海旅记 [Movie+SP]", "剧场版正片＋特典"},
		{"[组] 剧场版 星海旅记 [正片＋特典]", "剧场版正片＋特典"},
		{"[组] 星海旅记 [1080p][特典]", "特典"},
		{"[Movie Fansubs] 星海旅记 [1080p]", ""},
	} {
		if got := ParseReleaseContent(tc.title).Label; got != tc.want {
			t.Errorf("ParseReleaseContent(%q).Label = %q, want %q", tc.title, got, tc.want)
		}
	}
}

func TestReleaseCollectionFormats(t *testing.T) {
	for _, title := range []string{
		"[TOC] Magic Maker How 魔法制造者～异世界魔法的制作方法～ 1-12 [1080P][AVC AAC][CHT][MP4]",
		"[森] 灰色：幻影扳机/Grisaia - Phantom Trigger (01-13Fin 1080p HEVC AAC 简中)",
		"【极影字幕·毁片党】灰色：幻影扳机 第07-08集 GB_CN HEVC_opus 1080p",
		"[桜都字幕组] 飙马野郎 JOJO的奇妙冒险 / Steel Ball Run： JoJo no Kimyou na Bouken [01-12 Fin][1080P][简体内嵌]",
		"[组] 剧名 [01-12 END]", "[组] 剧名 【０１～１２】", "[组] 剧名 [01-12+SP]",
		"[组] 剧名 [01 - 12]", "[组] 剧名 EP01-EP12", "[组] 剧名 S01E01-E12",
		"[组] Show.Disc1.EP01-EP07.Remux", "[组] 剧名 TV01-26FIN 1880X1080", "[组] 剧名 第01至12话", "[组] 剧名 [172-191TV]",
		"[组] 剧名 [合辑]", "[组] 剧名 整季", "[组] 剧名 打包", "[组] 剧名 全 12 話",
		"[组] 剧名 [Batch]", "[组] 剧名 Complete Season", "[合集] 剧名 [1080p]",
	} {
		if !ParseReleaseVersion(title).Collection {
			t.Errorf("missed collection %q", title)
		}
	}
	for _, title := range []string{
		"[组] 剧名 [12 Fin]", "[组] 剧名 [12 END]", "[组] 剧名 [12 完]", "[组] 剧名 [12v2]",
		"[组] 剧名 S01E12", "[组] 剧名 第12集", "[组] 剧名 EP12", "[组] 剧名 [12]",
		"[组] 剧名 [2025-2026] [12]", "[组] 剧名 [2017-03-18] [853]",
		"[组] 剧名 [12] [720-1080p] [HEVC-10bit AAC]", "[组] 剧名 [12] [1920-1080]", "[组] 剧名 [12] [720-1080]",
		"[组] Cyberpunk Edgerunners 2 - 03 [WebRip 1080p HEVC-10bit AAC]",
		"[Batch Fansubs] Show - 12 [1080p]", "[组] 剧名 全1话 [1080p]",
	} {
		if ParseReleaseVersion(title).Collection {
			t.Errorf("single episode classified as a collection %q", title)
		}
	}
}
