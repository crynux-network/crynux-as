package service

import (
	"context"
	"crynux_as/config"
	"crynux_as/models"
	"strconv"
	"testing"
	"time"
)

func TestSharedKeySuspension(t *testing.T) {
	old := config.GetConfig()
	t.Cleanup(func() { config.SetConfigForTest(old) })
	config.SetConfigForTest(&config.AppConfig{Provider: config.ProviderConfig{KeyCooldownSeconds: 3600, KeySuspensionThreshold: 3}})
	db := setupSharedAPIKeyLimitsTestDB(t)
	ctx := context.Background()
	key := createTestSharedAPIKey(t, db, 1, "subject")
	other := createTestSharedAPIKey(t, db, 1, "other")
	read := func() models.SharedAPIKey {
		t.Helper()
		var row models.SharedAPIKey
		if err := db.First(&row, key.ID).Error; err != nil {
			t.Fatal(err)
		}
		return row
	}
	result := func(k models.SharedAPIKey, success bool) {
		t.Helper()
		if err := recordSharedKeyResult(ctx, db, k, success); err != nil {
			t.Fatal(err)
		}
	}
	expire := func() {
		t.Helper()
		if err := db.Model(&key).Update("cooldown_until", time.Now().Add(-time.Second)).Error; err != nil {
			t.Fatal(err)
		}
	}
	round := func() {
		t.Helper()
		for i := 0; i < 3; i++ {
			result(key, false)
		}
	}
	round()
	result(key, false)
	if row := read(); row.CooldownUntil == nil || row.ConsecutiveUnavailableCount != 0 || row.ConsecutiveCooldownCount != 1 {
		t.Fatal("late failure advanced a cooling key")
	}
	expire()
	round()
	expire()
	result(key, false)
	result(key, true)
	if row := read(); row.ConsecutiveUnavailableCount != 0 || row.ConsecutiveCooldownCount != 0 {
		t.Fatal("success did not reset both counts")
	}
	for i := 1; i <= 2; i++ {
		round()
		if row := read(); row.SuspendedAt != nil || row.CooldownUntil == nil || !row.CooldownUntil.After(time.Now()) || row.ConsecutiveCooldownCount != i {
			t.Fatalf("incorrect cooldown %d", i)
		}
		expire()
	}
	round()
	result(key, true)
	if row := read(); row.SuspendedAt == nil || !row.OwnerEnabled || row.CooldownUntil != nil || row.ConsecutiveCooldownCount != 3 {
		t.Fatal("expected suspension after nine failures")
	}
	keys, err := ListEligibleSharedAPIKeys(ctx, db, key.ServiceProvider)
	if err != nil || len(keys) != 1 || keys[0].ID != other.ID {
		t.Fatalf("unexpected eligible keys: %d, %v", len(keys), err)
	}
	if _, err := DisableSharedAPIKey(ctx, db, 2, key.PublicID); err == nil {
		t.Fatal("wrong owner")
	}
	if _, err := ResetSharedAPIKeyUsage(ctx, db, 1, key.PublicID); err != nil {
		t.Fatal(err)
	}
	if k, err := EnableSharedAPIKey(ctx, db, 1, key.PublicID); err != nil || k.SuspendedAt == nil {
		t.Fatal("duplicate enable cleared suspension", err)
	}
	if k, err := DisableSharedAPIKey(ctx, db, 1, key.PublicID); err != nil || k.SuspendedAt == nil || k.OwnerEnabled {
		t.Fatal("disable lost suspension", err)
	}
	restored, err := EnableSharedAPIKey(ctx, db, 1, key.PublicID)
	if err != nil || restored.SuspendedAt != nil || restored.ConsecutiveCooldownCount != 0 || !restored.OwnerEnabled {
		t.Fatal("restore failed", err)
	}
	result(*restored, false)
	result(key, true)
	result(key, false)
	result(key, false)
	if read().ConsecutiveUnavailableCount != 1 {
		t.Fatal("old attempt changed restored key")
	}
	keys, err = ListEligibleSharedAPIKeys(ctx, db, key.ServiceProvider)
	if err != nil || len(keys) != 2 {
		t.Fatal("key not restored", err)
	}
}

func TestSharedKeySuspensionThreshold(t *testing.T) {
	old := config.GetConfig()
	t.Cleanup(func() { config.SetConfigForTest(old) })
	db := setupSharedAPIKeyLimitsTestDB(t)
	ctx := context.Background()
	for _, threshold := range []int{1, 2} {
		config.SetConfigForTest(&config.AppConfig{Provider: config.ProviderConfig{KeyCooldownSeconds: 60, KeySuspensionThreshold: threshold}})
		key := createTestSharedAPIKey(t, db, uint(threshold), strconv.Itoa(threshold))
		for i := 0; i < 3; i++ {
			if err := recordSharedKeyResult(ctx, db, key, false); err != nil {
				t.Fatal(err)
			}
		}
		k, err := GetSharedAPIKeyByPublicID(ctx, db, key.UserID, key.PublicID)
		if err != nil || (k.SuspendedAt != nil) != (threshold == 1) {
			t.Fatal("wrong first round", err)
		}
		if threshold == 2 {
			if _, err := DisableSharedAPIKey(ctx, db, key.UserID, key.PublicID); err != nil {
				t.Fatal(err)
			}
			k, err = EnableSharedAPIKey(ctx, db, key.UserID, key.PublicID)
			if err != nil || k.CooldownUntil == nil || k.ConsecutiveCooldownCount != 1 {
				t.Fatal("ordinary cooldown bypassed", err)
			}
		}
	}
}
