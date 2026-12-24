package migrations

import (
	"time"

	"github.com/go-gormigrate/gormigrate/v2"
	"gorm.io/gorm"
)

type sharedKeyForM20261224 struct {
	ConsecutiveCooldownCount int        `gorm:"not null;default:0"`
	SuspendedAt              *time.Time `gorm:"default:null"`
	HealthGeneration         uint64     `gorm:"not null;default:0"`
}

func (sharedKeyForM20261224) TableName() string { return "shared_api_keys" }

func M20261224(db *gorm.DB) *gormigrate.Gormigrate {
	key := &sharedKeyForM20261224{}
	return gormigrate.New(db, gormigrate.DefaultOptions, []*gormigrate.Migration{{
		ID: "M20261224",
		Migrate: func(tx *gorm.DB) error {
			for _, field := range []string{"ConsecutiveCooldownCount", "SuspendedAt", "HealthGeneration"} {
				if err := tx.Migrator().AddColumn(key, field); err != nil {
					return err
				}
			}
			return nil
		},
		Rollback: func(tx *gorm.DB) error {
			for _, field := range []string{"HealthGeneration", "SuspendedAt", "ConsecutiveCooldownCount"} {
				if err := tx.Migrator().DropColumn(key, field); err != nil {
					return err
				}
			}
			return nil
		},
	}})
}
