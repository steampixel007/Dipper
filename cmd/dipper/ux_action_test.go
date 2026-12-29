package main

import (
	"errors"
	"strings"
	"testing"
	"time"
)

type independentTransferEngine struct {
	removalTestEngine
	commands chan string
}

func (e *independentTransferEngine) Pause(id string) error {
	e.commands <- "pause " + id
	return errors.New("暂停失败")
}

func (e *independentTransferEngine) Resume(id string) error {
	e.commands <- "resume " + id
	return nil
}

func TestTransferActionsAreScopedToTheirTask(t *testing.T) {
	s := uiFixture(t, "downloads")
	engine := &independentTransferEngine{commands: make(chan string, 6)}
	s.Engine = engine
	updates := make(chan func(), 6)
	s.Update = func(update func()) { updates <- update }
	first, second := s.Downloads[0].ID, s.Downloads[1].ID
	s.Downloads[1].Paused = true
	tt := newTestUI(t, s.view, 1320, 860)

	// Hold completions on the UI queue so both requests stay in flight.
	uiClick(t, tt, "暂停")
	uiClick(t, tt, "继续")
	if !tt.HasText("暂停中") || !tt.HasText("恢复中") {
		finishSubmission(t, s, updates)
		t.Fatal("an unrelated task was blocked or lost its progress label")
	}
	s.pauseDownload(0)
	s.changeDownloadBatch(nil, true)
	s.requestClose()
	if s.ClosePrompt || !s.Busy {
		t.Fatal("the window accepted close during a transfer")
	}
	seen := make(map[string]bool)
	for range 2 {
		select {
		case command := <-engine.commands:
			seen[command] = true
		case <-time.After(5 * time.Second):
			t.Fatal("independent transfer did not start")
		}
	}
	if !seen["pause "+first] || !seen["resume "+second] {
		t.Fatalf("commands = %v", seen)
	}
	select {
	case update := <-updates:
		update()
	case <-time.After(5 * time.Second):
		t.Fatal("no transfer completed")
	}
	tt.Frame()
	if !s.Busy || tt.HasText("暂停中") == tt.HasText("恢复中") {
		t.Fatal("the first completion did not leave exactly one active task")
	}
	finishSubmission(t, s, updates)
	tt.Frame()
	if len(engine.commands) != 0 || tt.HasText("暂停中") || tt.HasText("恢复中") {
		t.Fatal("a duplicate action ran or left a pending label")
	}
	if !strings.Contains(s.SaveError, "暂停失败") || s.Notice != "已恢复下载" {
		t.Fatalf("one result overwrote the other: %q, %q", s.SaveError, s.Notice)
	}
}

func TestUXActionRejectsRepeatedClicksUntilCompletion(t *testing.T) {
	updates := make(chan func(), 4)
	started := make(chan struct{})
	release := make(chan struct{})
	repeated := make(chan struct{}, 1)
	state := &State{Update: func(update func()) { updates <- update }}
	defer close(release)
	state.runAction(func() error {
		close(started)
		<-release
		return nil
	}, "已恢复下载")
	if !state.Busy {
		t.Error("the action must become busy before another click can be handled")
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("the first operation did not start")
	}
	state.runAction(func() error {
		repeated <- struct{}{}
		return nil
	}, "重复操作")
	select {
	case <-repeated:
		t.Fatal("a repeated click started a second operation")
	case <-time.After(50 * time.Millisecond):
	}
}

func TestUXActionClearsBusyAfterSuccessOrFailure(t *testing.T) {
	for _, operationError := range []error{nil, errors.New("下载恢复失败")} {
		t.Run(operationLabel(operationError), func(t *testing.T) {
			updates := make(chan func(), 1)
			state := &State{Update: func(update func()) { updates <- update }}
			state.runAction(func() error { return operationError }, "已恢复下载")
			select {
			case update := <-updates:
				update()
			case <-time.After(time.Second):
				t.Fatal("the action did not publish its result")
			}
			if state.Busy {
				t.Fatal("the completed action leaves controls disabled")
			}
			if operationError != nil {
				if state.SaveError != operationError.Error() {
					t.Fatalf("failure is not visible: %q", state.SaveError)
				}
				return
			}
			if state.Notice != "已恢复下载" || state.SaveError != "" {
				t.Fatalf("success feedback is incorrect: notice=%q error=%q", state.Notice, state.SaveError)
			}
		})
	}
}

func operationLabel(operationError error) string {
	if operationError != nil {
		return "failure"
	}
	return "success"
}
