package migrations

import (
	"github.com/go-gormigrate/gormigrate/v2"
	"gorm.io/gorm"
)

type taskJobForM20261229 struct {
	AbortReason uint8 `gorm:"type:tinyint unsigned;not null;default:0"`
}

func (taskJobForM20261229) TableName() string { return "task_jobs" }

func M20261229(db *gorm.DB) *gormigrate.Gormigrate {
	job := &taskJobForM20261229{}
	return gormigrate.New(db, gormigrate.DefaultOptions, []*gormigrate.Migration{{
		ID: "M20261229",
		Migrate: func(tx *gorm.DB) error {
			return tx.Migrator().AddColumn(job, "AbortReason")
		},
		Rollback: func(tx *gorm.DB) error {
			return tx.Migrator().DropColumn(job, "AbortReason")
		},
	}})
}
