package views

import (
	"reflect"
	"testing"
	"time"
)

func receiveUI(t *testing.T, queue <-chan func()) func() {
	t.Helper()
	select {
	case apply := <-queue:
		return apply
	case <-time.After(3 * time.Second):
		t.Fatal("worker did not post its completion")
		return nil
	}
}

func TestAsyncLoadCoalescesAndRejectsRoundTripResponse(t *testing.T) {
	var loader asyncLoad[string]
	queue := make(chan func(), 8)
	started := make(chan string, 8)
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	var applied []string
	request := func(key, value string, block bool) {
		loader.request(key, func(fn func()) { queue <- fn }, func() bool { return true }, func() func() {
			started <- value
			if block {
				<-release
			}
			return func() { applied = append(applied, value) }
		})
	}
	request("ipv4", "old", true)
	<-started
	request("ipv4", "duplicate", false)
	request("ipv6", "intermediate", false)
	request("ipv4", "latest", false)
	request("ipv4", "duplicate latest", false)
	select {
	case v := <-started:
		t.Fatalf("parallel/duplicate load started: %s", v)
	default:
	}
	release <- struct{}{}
	apply := receiveUI(t, queue)
	if len(applied) != 0 {
		t.Fatal("worker modified UI state")
	}
	apply()
	if len(applied) != 0 {
		t.Fatal("old A response survived A -> B -> A")
	}
	receiveUI(t, queue)()
	if !reflect.DeepEqual(applied, []string{"latest"}) {
		t.Fatalf("applied: %v", applied)
	}
	if got := <-started; got != "latest" {
		t.Fatalf("did not coalesce to latest request: %s", got)
	}
	if loader.running || loader.pending != nil {
		t.Fatal("loader did not become idle")
	}
}

func TestAsyncLoadRejectsChangedScopeBeforeNextFrame(t *testing.T) {
	var loader asyncLoad[int]
	queue := make(chan func(), 1)
	scope := 1
	applied := false
	loader.request(1, func(fn func()) { queue <- fn }, func() bool { return scope == 1 }, func() func() {
		return func() { applied = true }
	})
	apply := receiveUI(t, queue)
	scope = 2 // User navigated away before EnsureLoaded ran again.
	apply()
	if applied || loader.running {
		t.Fatal("stale completion was applied or kept loader busy")
	}
}
