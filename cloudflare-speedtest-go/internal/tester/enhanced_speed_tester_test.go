package tester

import (
	"context"
	"errors"
	"testing"
)

func TestDataCenterRequestHonorsCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	tester := NewEnhanced(5)
	tester.SetConfig("example.com", "", 0)
	_, _, err := tester.TestDataCenterOnlyContext(ctx, "127.0.0.1", false, 5)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("request did not honor context: %v", err)
	}
}
