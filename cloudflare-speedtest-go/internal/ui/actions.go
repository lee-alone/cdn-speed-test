package ui

import (
	"errors"
	"sync"
)

var errActionsBusy = errors.New("操作较多，请稍后重试")

type backgroundAction struct {
	work func() error
	done func(error)
}

// actionQueue serializes disk/config actions without making a frame wait for
// them. Completions are applied by the window's layout goroutine.
type actionQueue struct {
	requests   chan backgroundAction
	finished   chan struct{}
	mu         sync.Mutex
	ready      []func()
	stopped    bool
	invalidate func()
}

func newActionQueue(invalidate func()) *actionQueue {
	q := &actionQueue{
		requests:   make(chan backgroundAction, 32),
		finished:   make(chan struct{}),
		invalidate: invalidate,
	}
	go func() {
		defer close(q.finished)
		for a := range q.requests {
			err := a.work()
			if a.done != nil {
				q.post(func() { a.done(err) })
			} else {
				invalidate()
			}
		}
	}()
	return q
}

func (q *actionQueue) submit(work func() error, done func(error)) bool {
	select {
	case q.requests <- backgroundAction{work: work, done: done}:
		return true
	default:
		return false
	}
}

func (q *actionQueue) apply() {
	q.mu.Lock()
	ready := q.ready
	q.ready = nil
	q.mu.Unlock()
	for _, fn := range ready {
		fn()
	}
}

func (q *actionQueue) close() {
	q.mu.Lock()
	q.stopped = true
	q.ready = nil
	q.mu.Unlock()
	close(q.requests)
	<-q.finished
}

// post is safe for independent workers; callbacks are consumed by a UI frame.
func (q *actionQueue) post(fn func()) {
	q.mu.Lock()
	if q.stopped {
		q.mu.Unlock()
		return
	}
	q.ready = append(q.ready, fn)
	q.mu.Unlock()
	q.invalidate()
}

func (sh *Shell) PostUI(fn func()) { sh.actions.post(fn) }

// RunAsync implements views.Host. Callers and completion callbacks run on the
// UI goroutine; work must only touch thread-safe service state.
func (sh *Shell) RunAsync(work func() error, done func(error)) {
	if !sh.actions.submit(work, done) && done != nil {
		done(errActionsBusy)
	}
}
