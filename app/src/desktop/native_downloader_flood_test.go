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

func TestNativeConnPoolProgressiveFloodBackoffAndReset(t *testing.T) {
	pool := newNativeConnPoolWithOpener(5, 4, nil)
	before1 := time.Now()
	pool.RecordFloodWait(5, time.Second)
	d1 := time.Until(pool.floodUntil[5])
	if d1 < 1800*time.Millisecond || d1 > 2200*time.Millisecond {
		t.Fatalf("first flood cooldown should include +1s buffer (~2s), got %v (elapsed %v)", d1, time.Since(before1))
	}

	pool.RecordFloodWait(5, time.Second)
	d2 := time.Until(pool.floodUntil[5])
	if d2 < 2800*time.Millisecond || d2 > 3200*time.Millisecond {
		t.Fatalf("second consecutive flood cooldown should include +2s buffer (~3s), got %v", d2)
	}

	pool.RecordFloodSuccess(5)
	pool.floodMu.Lock()
	streak := pool.floodStreak[5]
	pool.floodMu.Unlock()
	if streak != 0 {
		t.Fatalf("expected flood streak reset to 0 after success, got %d", streak)
	}
}
