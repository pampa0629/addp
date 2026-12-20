// Package mysql assembles platform sessions for MySQL and OceanBase MySQL tenants.
package mysql

import (
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/addp/common/config"
	"github.com/addp/common/infra/database"
	driver "github.com/go-sql-driver/mysql"
	dialect "gorm.io/driver/mysql"
	"gorm.io/gorm"
)

// Dialector opens the selected physical database. Namespace allocation belongs
// to deployment and the migration owner.
func Dialector(cfg database.Config) (gorm.Dialector, error) {
	d, err := dialector(cfg, "")
	if err != nil {
		return nil, err
	}
	return d, nil
}

func dialector(cfg database.Config, provider string) (*platformDialector, error) {
	if cfg.DBName == "" || cfg.Schema != "" {
		return nil, fmt.Errorf("platform MySQL requires a physical database and no PostgreSQL schema")
	}
	tlsMode := ""
	switch cfg.SSLMode {
	case "", "disable":
	case "verify-full":
		tlsMode = "true"
	default:
		return nil, fmt.Errorf("unsupported platform MySQL TLS mode %q", cfg.SSLMode)
	}
	zone := config.GetTimezone()
	location, err := time.LoadLocation(zone)
	if err != nil {
		return nil, fmt.Errorf("platform database timezone: %w", err)
	}
	connection := driver.NewConfig()
	connection.User = cfg.User
	connection.Passwd = cfg.Password
	connection.Net = "tcp"
	connection.Addr = net.JoinHostPort(cfg.Host, cfg.Port)
	connection.DBName = cfg.DBName
	connection.TLSConfig = tlsMode
	connection.Timeout = cfg.ConnectTimeout
	connection.ParseTime = true
	connection.ClientFoundRows = true
	connection.Loc = location
	if err := connection.Apply(driver.TimeTruncate(time.Microsecond)); err != nil {
		return nil, err
	}
	connection.Params = map[string]string{
		"charset":               "utf8mb4",
		"time_zone":             "'" + zone + "'",
		"transaction_isolation": "'READ-COMMITTED'",
	}
	if provider == "oceanbase" {
		// Native MySQL JSON functions return utf8mb4_bin. Forcing a different
		// binary collation on literals there would reject JSON_TYPE comparisons.
		// OceanBase needs an explicit NO PAD collation after SET NAMES.
		connection.Params["collation_connection"] = "'utf8mb4_0900_bin'"
		connection.Params["ob_read_consistency"] = "3"
	}
	precision := 6
	return &platformDialector{Dialector: &dialect.Dialector{Config: &dialect.Config{
		DSN: connection.FormatDSN(), DSNConfig: connection, DefaultDatetimePrecision: &precision,
	}}}, nil
}

type platformDialector struct {
	*dialect.Dialector
}

// IsOceanBase uses the server version negotiated during driver initialization.
func (d *platformDialector) IsOceanBase() bool {
	return strings.Contains(d.ServerVersion, "-OceanBase_")
}

// Open checks the product before giving a migration or a runtime access to the pool.
func Open(provider string, cfg database.Config, options *gorm.Config) (*gorm.DB, error) {
	if !database.UsesMySQLDialect(provider) {
		return nil, fmt.Errorf("unsupported MySQL protocol provider %q", provider)
	}
	d, err := dialector(cfg, provider)
	if err != nil {
		return nil, err
	}
	db, err := gorm.Open(d, options)
	if err != nil {
		return nil, err
	}
	if !d.matches(provider) {
		if pool, poolErr := db.DB(); poolErr == nil {
			_ = pool.Close()
		}
		return nil, fmt.Errorf("platform database server does not match selected provider %q", provider)
	}
	return db, nil
}

func (d *platformDialector) matches(provider string) bool {
	return d.ServerVersion != "" && d.IsOceanBase() == (provider == "oceanbase")
}

// IsNowaitConflict applies only to SELECT ... FOR UPDATE NOWAIT. The same
// 1205 on a blocking statement must escape and abort its enclosing transaction.
func IsNowaitConflict(db *gorm.DB, err error) bool {
	e := Diagnostic(err)
	return e != nil && (e.Number == 3572 || (e.Number == 1205 && database.IsOceanBase(db)))
}

// RequiresTransactionRollback recognizes OceanBase's explicit rollback request.
// The caller must still confirm that ROLLBACK succeeded before trying again.
func (d *platformDialector) RequiresTransactionRollback(err error) bool {
	server := Diagnostic(err)
	return d.IsOceanBase() && server != nil && server.Number == 6002 &&
		server.SQLState == [5]byte{'2', '5', '0', '0', '0'}
}

// WallClockSQL samples the server clock when evaluating a scalar SELECT.
// Through ODP, CURRENT_TIMESTAMP can predate an earlier statement in the
// same transaction. Do not use a per-row clock for eligibility predicates.
func WallClockSQL(db *gorm.DB) string {
	if database.IsOceanBase(db) {
		return "SYSDATE(6)"
	}
	return "CURRENT_TIMESTAMP(6)"
}
