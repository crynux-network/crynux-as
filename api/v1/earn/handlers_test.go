package earn

import (
	"crynux_as/models"
	"testing"
	"time"
)

func TestKeyItemSuspended(t *testing.T) {
	now := time.Now()
	for _, enabled := range []bool{true, false} {
		item := keyItem(models.SharedAPIKey{OwnerEnabled: enabled, SuspendedAt: &now})
		if item["suspended"] != true || item["owner_enabled"] != enabled || item["cooldown_until"] != nil {
			t.Fatal("invalid suspended key response")
		}
	}
	if keyItem(models.SharedAPIKey{})["suspended"] != false {
		t.Fatal("expected explicit false")
	}
}
