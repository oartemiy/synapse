package projects

import (
	"fmt"
	"testing"
	"time"
)

func TestGuestLinkBoundary(t *testing.T) {
	now := time.Now().UTC()
	if GuestLinkActive(now, now, false) || GuestLinkActive(now.Add(time.Nanosecond), now, false) || GuestLinkActive(now, now.Add(time.Hour), true) || !GuestLinkActive(now.Add(-time.Nanosecond), now, false) {
		t.Fatal("invalid expiry boundary")
	}
	selection := GuestSelection{PageID: fmt.Sprintf("%032x", 1), Revision: 1, VersionIDs: []string{}, TTLDays: DefaultGuestDays}
	for i := 0; i <= 101; i++ {
		if selection.valid() != (i <= 100) {
			t.Fatalf("selection of %d versions", i)
		}
		selection.VersionIDs = append(selection.VersionIDs, fmt.Sprintf("%032x", i))
	}
}
