package ui

import (
	"reflect"
	"sync"
	"testing"
	"time"
)

func TestActionsDoNotWaitForSlowWorkAndApplyCompletionsOnFrame(t *testing.T) {
	wake := make(chan struct{}, 4)
	q := newActionQueue(func() { wake <- struct{}{} })
	started, release := make(chan struct{}), make(chan struct{})
	t.Cleanup(q.close)
	t.Cleanup(func() { close(release) })
	var completions []int
	q.submit(func() error {
		close(started)
		<-release
		return nil
	}, func(error) { completions = append(completions, 1) })
	<-started
	if !q.submit(func() error { return nil }, func(error) { completions = append(completions, 2) }) {
		t.Fatal("could not queue another action while worker was blocked")
	}
	q.apply()
	if len(completions) != 0 {
		t.Fatal("completion ran before the slow work finished")
	}
	release <- struct{}{}
	for range 2 {
		select {
		case <-wake:
		case <-time.After(2 * time.Second):
			t.Fatal("background work did not complete")
		}
	}
	if len(completions) != 0 {
		t.Fatal("worker mutated UI state before the frame applied completions")
	}
	q.apply()
	if !reflect.DeepEqual(completions, []int{1, 2}) {
		t.Fatalf("completions out of order: %v", completions)
	}
}

func TestIndependentWorkersPostUIAndIgnoreClosedWindow(t *testing.T) {
	q := newActionQueue(func() {})
	started, release := make(chan struct{}), make(chan struct{})
	q.submit(func() error { close(started); <-release; return nil }, nil)
	<-started
	var workers sync.WaitGroup
	var applied int
	for range 20 {
		workers.Add(1)
		go func() { defer workers.Done(); q.post(func() { applied++ }) }()
	}
	workers.Wait()
	if applied != 0 {
		t.Fatal("worker changed UI before frame")
	}
	q.apply()
	if applied != 20 {
		t.Fatalf("lost completions: %d", applied)
	}
	close(release)
	q.close()
	q.post(func() { applied++ })
	q.apply()
	if applied != 20 {
		t.Fatal("closed window accepted a late UI callback")
	}
}

func TestActionQueueFullDoesNotBlockFrame(t *testing.T) {
	q := newActionQueue(func() {})
	started, release := make(chan struct{}), make(chan struct{})
	t.Cleanup(q.close)
	t.Cleanup(func() { close(release) })
	q.submit(func() error { close(started); <-release; return nil }, nil)
	<-started
	for range cap(q.requests) {
		if !q.submit(func() error { return nil }, nil) {
			t.Fatal("queue filled too soon")
		}
	}
	if q.submit(func() error { return nil }, nil) {
		t.Fatal("full queue should reject work without waiting")
	}
}
