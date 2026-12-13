package main

import (
	"testing"
)

func TestUIBrowseFollowedCardHidesDownloadCount(t *testing.T) {
	state := uiFixture(t, "browse")
	tester := newTestUI(t, state.view, 1320, 860)
	uiRequireText(t, tester, "已追番")
	if tester.HasText("已完成 1 个下载") {
		t.Fatalf("browse cards show a completed download count; texts=%q", tester.Texts())
	}
}
