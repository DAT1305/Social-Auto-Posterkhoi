package timing

import (
	"testing"
	"time"
)

func TestNormalizeScheduledAtClampsPastTime(t *testing.T) {
	now := time.Date(2026, 3, 18, 10, 0, 0, 0, time.UTC)
	got, err := NormalizeScheduledAt("2026-03-18T09:00:00Z", "Asia/Ho_Chi_Minh", now)
	if err != nil {
		t.Fatalf("NormalizeScheduledAt returned error: %v", err)
	}

	want := now.Add(5 * time.Minute)
	if !got.Equal(want) {
		t.Fatalf("expected %s, got %s", want.Format(time.RFC3339), got.Format(time.RFC3339))
	}
}

func TestSuggestedSlotsReturnsOrderedUTCSlots(t *testing.T) {
	now := time.Date(2026, 3, 18, 10, 15, 0, 0, time.UTC)
	slots := SuggestedSlots(now, "Asia/Ho_Chi_Minh", 3)
	if len(slots) != 3 {
		t.Fatalf("expected 3 slots, got %d", len(slots))
	}
	if !slots[0].Before(slots[1]) || !slots[1].Before(slots[2]) {
		t.Fatalf("slots are not strictly increasing: %#v", slots)
	}
	if slots[0].Location() != time.UTC {
		t.Fatalf("expected UTC slot, got %s", slots[0].Location())
	}
}
