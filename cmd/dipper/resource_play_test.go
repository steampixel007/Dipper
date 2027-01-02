package main

import (
	"path/filepath"
	"testing"
	"time"
)

func TestUIResourceRowShowsDownloadState(t *testing.T) {
	s := uiFixture(t, "detail")
	s.ViewResources, s.Backfill = true, true
	s.Downloads[1].Failed = true
	s.Downloads[1].Error = "连接超时，请重试"
	tt := newTestUI(t, s.view, 1320, 860)
	uiRequireText(t, tt, "下载中 43%", "已有任务", "失败")
	failures := func() int {
		count := 0
		for _, text := range tt.Texts() {
			if text == "失败" {
				count++
			}
		}
		return count
	}
	if got := failures(); got != 1 {
		t.Fatalf("failed resource badges = %d, want 1", got)
	}
	s.Downloads[0].Progress = 1
	s.Downloads[1].Failed = false
	tt.Frame()
	if tt.HasText("下载中 43%") {
		t.Error("a completed download still shows its progress on the resource row")
	}
	if got := failures(); got != 0 {
		t.Error("a recovered download still shows failure on the resource row")
	}
	if !tt.HasText("已有任务") {
		t.Fatal("recovered downloads do not read as in the library")
	}
}

func TestUIResourceRowPlayOpensDownloadedRelease(t *testing.T) {
	s := uiFixture(t, "detail")
	s.ViewResources, s.Backfill = true, true
	played := make(chan string, 1)
	engine := &playTestEngine{files: []string{filepath.Join(s.Root, "星海旅记", "episode.mkv")}}
	s.Engine = engine
	s.PlayFile = func(path string) error {
		played <- path
		return nil
	}
	updates := make(chan func(), 2)
	s.Update = func(fn func()) { updates <- fn }
	s.Downloads[0].Progress = 1
	tt := newTestUI(t, s.view, 1320, 860)
	if _, ok := tt.Find("播放"); !ok {
		t.Fatalf("a downloaded resource must offer 播放; texts=%q", tt.Texts())
	}
	uiClick(t, tt, "播放")
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	var path string
	for path == "" && s.SaveError == "" {
		select {
		case path = <-played:
		case fn := <-updates:
			fn()
		case <-deadline.C:
			t.Fatal("play did not open a file")
		}
	}
	if path != filepath.Join(s.Root, "星海旅记", "episode.mkv") {
		t.Fatalf("played %q, want the downloaded episode", path)
	}
}
