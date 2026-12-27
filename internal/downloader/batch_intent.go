package downloader

import (
	"errors"
)

// BatchPause and BatchResume persist the selected intents in one checkpoint.
// The returned map contains per-task failures; successful IDs are absent.
func (e *Engine) BatchPause(ids []string) map[string]error  { return e.batchIntent(ids, true) }
func (e *Engine) BatchResume(ids []string) map[string]error { return e.batchIntent(ids, false) }

func (e *Engine) batchIntent(ids []string, paused bool) map[string]error {
	failures := make(map[string]error)
	e.mu.Lock()
	if e.closed {
		for _, id := range ids {
			failures[id] = ErrClosed
		}
		e.mu.Unlock()
		return failures
	}
	type previous struct {
		j      *entry
		policy policyState
		order  uint64
	}
	selected := make([]previous, 0, len(ids))
	seen := make(map[string]bool, len(ids))
	now, awake, online := e.now(), e.awake(), e.isOnlineLocked()
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		j := e.tasks[id]
		if j == nil {
			failures[id] = ErrNotFound
			continue
		}
		e.sampleLocked(j, now, awake, online)
		selected = append(selected, previous{j: j, policy: j.Policy, order: j.queueOrder})
		if paused {
			j.Policy.Paused = true
		} else {
			if j.Policy.Paused || j.Policy.ManuallyStopped || j.err != nil {
				e.enqueueLocked(j)
			}
			j.Policy.Paused, j.Policy.ManuallyStopped = false, false
		}
	}
	if len(selected) == 0 {
		e.mu.Unlock()
		return failures
	}
	if err := e.saveLocked(); err != nil {
		for _, old := range selected {
			old.j.Policy, old.j.queueOrder = old.policy, old.order
			failures[old.j.ID] = err
		}
		e.mu.Unlock()
		return failures
	}
	var countersChanged bool
	for _, old := range selected {
		j := old.j
		if paused {
			e.cancelStartLocked(j)
			before := j.savedTask
			if err := e.detachLocked(j); err != nil {
				failures[j.ID] = err
			}
			countersChanged = countersChanged || !sameSavedTaskCore(&before, &j.savedTask) || !sameSavedTaskCounters(&before, &j.savedTask)
		} else {
			j.err = nil
		}
	}
	if countersChanged {
		if err := e.saveLocked(); err != nil {
			for _, old := range selected {
				failures[old.j.ID] = errors.Join(failures[old.j.ID], err)
			}
		}
	}
	e.scheduleLocked(false)
	e.mu.Unlock()
	if !paused {
		for _, old := range selected {
			if err := e.startTask(old.j.ID); err != nil {
				failures[old.j.ID] = err
			}
		}
	}
	return failures
}
