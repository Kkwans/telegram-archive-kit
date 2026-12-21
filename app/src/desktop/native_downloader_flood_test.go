package main

import (
	"context"
	"testing"
	"time"
)

func TestNativeConnPoolSharedFloodCooldown(t *testing.T) {
	pool := newNativeConnPoolWithOpener(5, 4, nil)
	// Short flood wait should block another concurrent caller on the same DC.
	pool.RecordFloodWait(5, time.Second)

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if err := pool.WaitFloodCooldown(ctx, 5); err == nil {
		t.Fatal("expected WaitFloodCooldown on DC 5 to wait for active cooldown")
	}

	// Different DC must not be blocked by DC 5's cooldown.
	otherCtx, otherCancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer otherCancel()
	if err := pool.WaitFloodCooldown(otherCtx, 2); err != nil {
		t.Fatalf("expected DC 2 not to be affected by DC 5 cooldown, got %v", err)
	}
}
