package migrate

import (
	"crynux_as/migrate/migrations"

	"github.com/go-gormigrate/gormigrate/v2"
	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

var migrationScripts []*gormigrate.Gormigrate

func Migrate() error {
	for _, migrationScript := range migrationScripts {
		if err := migrationScript.Migrate(); err != nil {
			log.Errorf("Migrate: %v", err)
			return err
		}
	}

	return nil
}

func Rollback() error {
	lastMigration := migrationScripts[len(migrationScripts)-1]

	if err := lastMigration.RollbackLast(); err != nil {
		log.Errorf("Migrate: %v", err)
		return err
	}

	return nil
}

func InitMigration(db *gorm.DB) {
	// Set() returns clone=0; Session() keeps table_options while isolating each query Statement.
	db = db.Set("gorm:table_options", "CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci").Session(&gorm.Session{})

	// Add new migrations here
	migrationScripts = append(migrationScripts, migrations.M20260723(db))
	migrationScripts = append(migrationScripts, migrations.M20260724(db))
	migrationScripts = append(migrationScripts, migrations.M20260725(db))
	migrationScripts = append(migrationScripts, migrations.M20260729(db))
	migrationScripts = append(migrationScripts, migrations.M20260825(db))
	migrationScripts = append(migrationScripts, migrations.M20260826(db))
	migrationScripts = append(migrationScripts, migrations.M20260907(db))
	migrationScripts = append(migrationScripts, migrations.M20260908(db))
	migrationScripts = append(migrationScripts, migrations.M20260910(db))
	migrationScripts = append(migrationScripts, migrations.M20260916(db))
	migrationScripts = append(migrationScripts, migrations.M20260917(db))
	migrationScripts = append(migrationScripts, migrations.M20260918(db))
	migrationScripts = append(migrationScripts, migrations.M20260919(db))
	migrationScripts = append(migrationScripts, migrations.M20260920(db))
	migrationScripts = append(migrationScripts, migrations.M20260921(db))
	migrationScripts = append(migrationScripts, migrations.M20261008(db))
	migrationScripts = append(migrationScripts, migrations.M20261009(db))
	migrationScripts = append(migrationScripts, migrations.M20261010(db))
	migrationScripts = append(migrationScripts, migrations.M20261021(db))
	migrationScripts = append(migrationScripts, migrations.M20261024(db))
	migrationScripts = append(migrationScripts, migrations.M20261025(db))
	migrationScripts = append(migrationScripts, migrations.M20261026(db))
	migrationScripts = append(migrationScripts, migrations.M20261027(db))
	migrationScripts = append(migrationScripts, migrations.M20261028(db))
	migrationScripts = append(migrationScripts, migrations.M20261029(db))
	migrationScripts = append(migrationScripts, migrations.M20261030(db))
	migrationScripts = append(migrationScripts, migrations.M20261031(db))
	migrationScripts = append(migrationScripts, migrations.M20261101(db))
	migrationScripts = append(migrationScripts, migrations.M20261102(db))
	migrationScripts = append(migrationScripts, migrations.M20261103(db))
	migrationScripts = append(migrationScripts, migrations.M20261104(db))
	migrationScripts = append(migrationScripts, migrations.M20261127(db))
	migrationScripts = append(migrationScripts, migrations.M20261224(db))
	migrationScripts = append(migrationScripts, migrations.M20261229(db))
}
