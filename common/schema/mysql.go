package schema

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"time"

	"github.com/addp/common/infra/database"
	"gorm.io/gorm"
)

const mysqlMigrationLock = "SHA2(CONCAT('addp.schema/', DATABASE(), '/', ?), 256)"

// MigrateMySQL coordinates a retryable owner migration in the selected physical
// database. Apply must be able to resume after any committed DDL statement.
func MigrateMySQL(db *gorm.DB, owner string, version int64, apply func(*gorm.DB) error) error {
	return MigrateMySQLWithData(db, owner, version, apply, nil)
}

// MigrateMySQLWithData commits the data migration and completion revision
// together after retryable DDL. The callback receives the last completed version.
func MigrateMySQLWithData(db *gorm.DB, owner string, version int64, apply func(*gorm.DB) error, data func(*gorm.DB, int64) error) error {
	return migrateMySQL(db, owner, version, apply, data, nil)
}

// MigrateMySQLVerified checks the live contract under the migration lock on every
// deployment, including when the installed revision is already current.
func MigrateMySQLVerified(db *gorm.DB, owner string, version int64, apply, verify func(*gorm.DB) error) error {
	return migrateMySQL(db, owner, version, apply, nil, verify)
}

func migrateMySQL(db *gorm.DB, owner string, version int64, apply func(*gorm.DB) error, data func(*gorm.DB, int64) error, verify func(*gorm.DB) error) error {
	if db == nil || db.Dialector.Name() != "mysql" || !validMySQLSchemaOwner(owner) || version < 1 || apply == nil {
		return fmt.Errorf("invalid MySQL schema migration contract: %q version %d", owner, version)
	}
	return db.Connection(func(connection *gorm.DB) (migrationErr error) {
		conn := connection.Session(&gorm.Session{NewDB: true})
		var acquired int
		if err := conn.Raw("SELECT GET_LOCK("+mysqlMigrationLock+", 30)", owner).Scan(&acquired).Error; err != nil {
			return fmt.Errorf("acquire MySQL schema migration lock for %s: %w", owner, err)
		}
		if acquired != 1 {
			return fmt.Errorf("timed out acquiring MySQL schema migration lock for %s", owner)
		}
		defer func() {
			// The startup context can expire during a migration. Release using the
			// same connection, independently of the canceled startup context.
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			var released int
			err := conn.WithContext(ctx).Raw("SELECT RELEASE_LOCK("+mysqlMigrationLock+")", owner).Scan(&released).Error
			if err == nil && released == 1 {
				return
			}
			// Do not return a connection that might still hold the lock to the pool.
			_ = connection.Statement.ConnPool.(*sql.Conn).Raw(func(any) error { return driver.ErrBadConn })
			if err == nil {
				err = errors.New("migration lock was not held")
			}
			migrationErr = errors.Join(migrationErr, fmt.Errorf("release MySQL schema migration lock for %s: %w", owner, err))
		}()
		var installed bool
		if err := conn.Raw(`SELECT EXISTS (SELECT 1 FROM information_schema.tables
			WHERE table_schema = DATABASE() AND table_name = 'startup_schema_revision')`).Scan(&installed).Error; err != nil {
			return err
		}
		if !installed {
			if err := conn.Exec(`CREATE TABLE IF NOT EXISTS startup_schema_revision (
				owner VARCHAR(64) NOT NULL PRIMARY KEY,
				version BIGINT NOT NULL,
				pending_version BIGINT NOT NULL
			) ENGINE=InnoDB`).Error; err != nil {
				return err
			}
		}
		current, err := readMySQLSchemaRevision(conn, "startup_schema_revision", owner)
		if err != nil {
			return err
		}
		if current.PendingVersion != 0 && current.PendingVersion != version {
			return fmt.Errorf("schema %s has unfinished MySQL migration to version %d; process requires %d", owner, current.PendingVersion, version)
		}
		if current.Version > version {
			return fmt.Errorf("schema %s version %d is newer than this process requires (%d)", owner, current.Version, version)
		}
		if current.Version == version && current.PendingVersion == 0 {
			if verify != nil {
				if err := verify(conn); err != nil {
					return errors.Join(err, conn.Exec("UPDATE startup_schema_revision SET pending_version = ? WHERE owner = ?", version, owner).Error)
				}
			}
			return nil
		}
		if err := conn.Exec(`INSERT INTO startup_schema_revision (owner, version, pending_version) VALUES (?, 0, ?)
			ON DUPLICATE KEY UPDATE pending_version = ?`, owner, version, version).Error; err != nil {
			return err
		}
		if err := apply(conn.Session(&gorm.Session{NewDB: true})); err != nil {
			return fmt.Errorf("migrate MySQL schema %s to %d: %w", owner, version, err)
		}
		if verify != nil {
			if err := verify(conn); err != nil {
				return err
			}
		}
		return conn.Transaction(func(tx *gorm.DB) error {
			if data != nil {
				if err := data(tx, current.Version); err != nil {
					return fmt.Errorf("migrate MySQL data for %s to %d: %w", owner, version, err)
				}
			}
			return tx.Exec("UPDATE startup_schema_revision SET version = ?, pending_version = 0 WHERE owner = ?", version, owner).Error
		})
	})
}

// RequireMySQL verifies the owner revision without writing to the selected database.
func RequireMySQL(db *gorm.DB, owner string, version int64) error {
	if db == nil || db.Dialector.Name() != "mysql" || !validMySQLSchemaOwner(owner) || version < 1 {
		return fmt.Errorf("invalid MySQL schema requirement: %q", owner)
	}
	return requireMySQLRevision(db, "startup_schema_revision", owner, version)
}

func requireMySQLRevision(db *gorm.DB, table, owner string, version int64) error {
	revision, err := readMySQLSchemaRevision(db, table, owner)
	if err != nil {
		return fmt.Errorf("cannot read installed MySQL schema revision for %s: %w", owner, err)
	}
	if revision.PendingVersion != 0 {
		return fmt.Errorf("schema %s has unfinished MySQL migration to version %d", owner, revision.PendingVersion)
	}
	if revision.Version != version {
		return fmt.Errorf("schema %s version mismatch: database=%d process=%d; complete the deployment migration before startup", owner, revision.Version, version)
	}
	return nil
}

type mysqlSchemaRevision struct {
	Version        int64
	PendingVersion int64
}

func readMySQLSchemaRevision(db *gorm.DB, table, owner string) (mysqlSchemaRevision, error) {
	var revision mysqlSchemaRevision
	err := db.Table(table).Select("version, pending_version").Where("owner = ?", owner).Scan(&revision).Error
	return revision, err
}

func validMySQLSchemaOwner(owner string) bool {
	return len(owner) <= 64 && namePattern.MatchString(owner)
}

// EnsureMySQLCheckedColumn installs a column and its named check under the
// owner migration lock. All SQL fragments come from the owner's static DDL.
// OceanBase commits the two changes separately, so a retry must check both.
func EnsureMySQLCheckedColumn(conn *gorm.DB, table, column, definition, check, predicate string) error {
	var hasColumn, hasCheck int
	if err := conn.Raw(`SELECT
 (SELECT COUNT(*) FROM information_schema.columns WHERE table_schema=DATABASE() AND table_name=? AND column_name=?),
 (SELECT COUNT(*) FROM information_schema.table_constraints WHERE constraint_schema=DATABASE() AND table_name=? AND constraint_name=? AND constraint_type='CHECK')`,
		table, column, table, check).Row().Scan(&hasColumn, &hasCheck); err != nil {
		return err
	}
	change := ""
	if hasColumn == 0 {
		change = "ADD COLUMN " + column + " " + definition
	}
	return applyCheckedColumn(conn, table, change, check, predicate, hasCheck != 0)
}

func applyCheckedColumn(conn *gorm.DB, table, change, check, predicate string, installed bool) error {
	for _, statement := range checkedColumnDDL(table, change, check, predicate, installed, database.IsOceanBase(conn)) {
		if err := conn.Exec(statement).Error; err != nil {
			return err
		}
	}
	return nil
}

// The column may already have committed when an OceanBase installation resumes.
func checkedColumnDDL(table, change, check, predicate string, installed, separate bool) []string {
	alter := "ALTER TABLE " + table + " "
	add := "ADD CONSTRAINT " + check + " CHECK (" + predicate + ")"
	switch {
	case change == "" && installed:
		return nil
	case change == "":
		return []string{alter + add}
	case installed:
		return []string{alter + change}
	case separate:
		return []string{alter + change, alter + add}
	default:
		return []string{alter + change + ", " + add}
	}
}

// ReplaceMySQLCheck keeps the old guard until the replacement is enforced.
// The owner resolves both names from its catalog under the migration lock.
func ReplaceMySQLCheck(conn *gorm.DB, table, previous, add string, installed bool) error {
	if previous == "" {
		if !installed {
			return fmt.Errorf("no check to replace on %s", table)
		}
		return nil
	}
	alter := "ALTER TABLE " + table + " "
	drop := "DROP CHECK `" + previous + "`"
	if !installed {
		if !database.IsOceanBase(conn) {
			return conn.Exec(alter + drop + ", " + add).Error
		}
		if err := conn.Exec(alter + add).Error; err != nil {
			return err
		}
	}
	return conn.Exec(alter + "DROP CONSTRAINT `" + previous + "`").Error
}
