package transcode

import (
	"errors"
	"testing"
)

func TestStreamerPerUserAndGlobalConcurrencyLimits(t *testing.T) {
	s := NewStreamerWithPerUser("ffmpeg", 2, 1, 2)

	relA, err := s.acquireSlot("user-a")
	if err != nil {
		t.Fatalf("expected first slot for user-a, got %v", err)
	}

	// Same user cannot take a 2nd concurrent slot even though global capacity is 2
	if _, err := s.acquireSlot("user-a"); !errors.Is(err, ErrUserBusy) {
		t.Fatalf("expected ErrUserBusy for user-a 2nd slot, got %v", err)
	}

	// Different user CAN take the 2nd global slot
	relB, err := s.acquireSlot("user-b")
	if err != nil {
		t.Fatalf("expected slot for user-b, got %v", err)
	}

	// 3rd user hits global ErrBusy
	if _, err := s.acquireSlot("user-c"); !errors.Is(err, ErrBusy) {
		t.Fatalf("expected ErrBusy for user-c when full, got %v", err)
	}

	// Releasing user-a frees both per-user and global slots
	relA()
	relA2, err := s.acquireSlot("user-a")
	if err != nil {
		t.Fatalf("expected user-a to re-acquire after release, got %v", err)
	}
	relA2()
	relB()
}
