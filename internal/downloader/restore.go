package downloader

import (
	"context"
	"errors"
)

// StartRestore attaches saved active tasks in queue order after the caller has opened its UI.
// It is used with Config.DeferRestore; only one restore worker can run.
func (e *Engine) StartRestore() {
	e.restoreOnce.Do(func() {
		e.mu.Lock()
		if e.closed {
			e.mu.Unlock()
			return
		}
		tasks := e.orderedTasksLocked()
		ids := make([]string, 0, len(tasks))
		for _, task := range tasks {
			if !task.Policy.Paused && !task.Policy.ManuallyStopped && !task.Policy.AutoStopped {
				ids = append(ids, task.ID)
			}
		}
		e.restoreDone = make(chan struct{})
		done := e.restoreDone
		e.mu.Unlock()
		go func() {
			defer close(done)
			for _, id := range ids {
				if e.ctx.Err() != nil {
					return
				}
				_ = e.startTask(id)
			}
		}()
	})
}

func (e *Engine) cancelStartLocked(j *entry) {
	j.startGeneration++
	if j.startCancel != nil {
		j.startCancel()
		j.startCancel = nil
	}
}

func (e *Engine) startTask(id string) error {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return ErrClosed
	}
	j := e.tasks[id]
	if j == nil {
		e.mu.Unlock()
		return ErrNotFound
	}
	if j.Policy.Paused || j.Policy.ManuallyStopped || j.Policy.AutoStopped || j.torrent != nil || j.startCancel != nil {
		e.mu.Unlock()
		return nil
	}
	ctx, cancel := context.WithCancel(e.ctx)
	j.startCancel = cancel
	j.startGeneration++
	generation := j.startGeneration
	saved := j.savedTask
	e.mu.Unlock()

	spec, cachedTrackers, candidate, err := e.prepareStart(saved, ctx)
	e.mu.Lock()
	defer e.mu.Unlock()
	if j.startGeneration == generation {
		j.startCancel = nil
	}
	cancel()
	if e.closed || e.tasks[id] != j || j.startGeneration != generation || j.Policy.Paused || j.Policy.ManuallyStopped || j.Policy.AutoStopped {
		if err := ctx.Err(); err != nil {
			return err
		}
		return context.Canceled
	}
	if err == nil {
		err = e.addLocked(j, spec, e.cachedStartTrackersLocked(saved, spec, cachedTrackers, candidate))
	}
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			j.err = err
		}
		return err
	}
	e.scheduleLocked(false)
	return nil
}
