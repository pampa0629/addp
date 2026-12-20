package mysql

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/addp/common/infra/database"
	driver "github.com/go-sql-driver/mysql"
	dialect "gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func TestConnectionConfiguration(t *testing.T) {
	t.Setenv("TZ", "Asia/Tokyo")
	cfg := database.Config{Host: "::1", Port: "3306", User: "platform", Password: "test@p:/credentials", DBName: "fixture", SSLMode: "verify-full", ConnectTimeout: 3 * time.Second}
	value, err := Dialector(cfg)
	if err != nil {
		t.Fatal(err)
	}
	// Native MySQL keeps its SET NAMES default for comparisons with JSON.
	_, raw, ok := strings.Cut(value.(*platformDialector).DSN, "?")
	params, err := url.ParseQuery(raw)
	if !ok || err != nil || !slices.Equal(params["charset"], []string{"utf8mb4"}) ||
		params.Has("collation") || params.Has("collation_connection") {
		t.Fatalf("session charset=%q handshake=%q connection=%q", params["charset"], params["collation"], params["collation_connection"])
	}
	parsed, err := driver.ParseDSN(value.(*platformDialector).DSN)
	if err != nil {
		t.Fatal(err)
	}

	if params.Get("timeTruncate") != time.Microsecond.String() {
		t.Errorf("bound time precision = %q, want microseconds", params.Get("timeTruncate"))
	}
	d := value.(*platformDialector)
	options := &gorm.Config{}
	if err := d.Apply(options); err != nil {
		t.Fatal(err)
	}
	if d.DefaultDatetimePrecision == nil || *d.DefaultDatetimePrecision != 6 {
		t.Error("automatic timestamps must match DATETIME(6)")
	}
	if err != nil || !parsed.ParseTime || !parsed.ClientFoundRows || parsed.Params["time_zone"] != "'Asia/Tokyo'" || params.Get("charset") != "utf8mb4" || parsed.Params["transaction_isolation"] != "'READ-COMMITTED'" {
		t.Fatal("driver DSN lost time, charset, matched row or isolation settings")
	}
	if !parsed.ClientFoundRows || parsed.Addr != "[::1]:3306" || parsed.Passwd != cfg.Password || parsed.DBName != cfg.DBName ||
		parsed.TLSConfig != "true" || parsed.Timeout != cfg.ConnectTimeout || parsed.Loc.String() != "Asia/Tokyo" {
		t.Fatal("platform MySQL connection settings changed")
	}
	cfg.Schema = "common"
	if _, err := Dialector(cfg); err == nil {
		t.Fatal("PostgreSQL namespace accepted as a MySQL connection setting")
	}
}

func TestPlatformConnectionAgainstMySQL(t *testing.T) {
	name := os.Getenv("ADDP_TEST_MYSQL_PLATFORM_DATABASE")
	if name == "" {
		t.Skip("run the platform-database MySQL gate")
	}
	t.Setenv("TZ", "Asia/Tokyo")
	driver, err := Dialector(database.Config{
		Host: os.Getenv("ADDP_TEST_MYSQL_HOST"), Port: os.Getenv("ADDP_TEST_MYSQL_PORT"),
		User: os.Getenv("ADDP_TEST_MYSQL_USER"), Password: os.Getenv("ADDP_TEST_MYSQL_PASSWORD"),
		DBName: name, ConnectTimeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	db, err := gorm.Open(driver, &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatal("failed to open gate-owned MySQL:", err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	db = db.WithContext(t.Context())
	check := func(conn *gorm.DB) (int64, error) {
		var id int64
		var physicalDB, zone, charset string
		var compatible bool
		var value time.Time
		err := conn.Raw("SELECT CONNECTION_ID(), DATABASE(), @@SESSION.time_zone, @@SESSION.character_set_connection, JSON_TYPE(JSON_EXTRACT('{\"n\":1}', '$.n')) <> 'NULL', CAST('2026-01-01 12:00:00' AS DATETIME)").
			Row().Scan(&id, &physicalDB, &zone, &charset, &compatible, &value)
		if err != nil {
			return 0, err
		}
		if physicalDB != name || zone != "Asia/Tokyo" || charset != "utf8mb4" || !compatible ||
			value.Format(time.RFC3339) != "2026-01-01T12:00:00+09:00" {
			t.Fatalf("session %d database=%q zone=%q charset=%q json_comparison=%t datetime=%v", id, physicalDB, zone, charset, compatible, value)
		}
		return id, nil
	}
	err = db.Connection(func(conn *gorm.DB) error {
		first, err := check(conn)
		if err != nil {
			return err
		}
		if err := db.Connection(func(other *gorm.DB) error {
			second, err := check(other)
			if err == nil && second == first {
				t.Fatal("expected two physical connections")
			}
			return err
		}); err != nil {
			return err
		}
		if err := conn.Exec("CREATE TEMPORARY TABLE platform_mysql_probe (id INT PRIMARY KEY, label VARCHAR(40)) ENGINE=InnoDB").Error; err != nil {
			return err
		}
		defer func() {
			if err := conn.Session(&gorm.Session{NewDB: true}).Exec("DROP TEMPORARY TABLE platform_mysql_probe").Error; err != nil {
				t.Errorf("drop connection-local fixture: %v", err)
			}
		}()

		rollback := errors.New("rollback fixture")
		err = conn.Transaction(func(tx *gorm.DB) error {
			if err := tx.Exec("INSERT INTO platform_mysql_probe VALUES (1, ?)", "会话 🧪").Error; err != nil {
				return err
			}
			var label string
			if err := tx.Raw("SELECT label FROM platform_mysql_probe WHERE id = 1").Row().Scan(&label); err != nil {
				return err
			}
			if label != "会话 🧪" {
				t.Fatalf("unexpected Unicode value %q", label)
			}
			return rollback
		})
		if !errors.Is(err, rollback) {
			t.Fatalf("transaction did not return its rollback cause: %v", err)
		}
		if err := conn.Exec("INSERT INTO platform_mysql_probe VALUES (1, 'after rollback')").Error; err != nil {
			return err
		}
		err = conn.Session(&gorm.Session{}).Exec("INSERT INTO platform_mysql_probe VALUES (1, 'conflict')").Error
		if !errors.Is(err, gorm.ErrDuplicatedKey) {
			t.Fatalf("duplicate key was not translated: %v", err)
		}
		t.Logf("two physical sessions bound to %s with Asia/Tokyo and utf8mb4, InnoDB rollback and duplicate key translation verified", name)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestDeploymentProductAndConnectionDefaults(t *testing.T) {
	t.Setenv("TZ", "Asia/Shanghai")
	for _, provider := range []string{"mysql", "oceanbase"} {
		d, err := dialector(database.Config{DBName: "system", Host: "db", Port: "2883"}, provider)
		if err != nil {
			t.Fatal(err)
		}
		if d.matches(provider) {
			t.Fatal("accepted an empty server version")
		}
		params := d.DSNConfig.Params
		if params["transaction_isolation"] != "'READ-COMMITTED'" || params["time_zone"] != "'Asia/Shanghai'" {
			t.Fatal(params)
		}
		if (params["ob_read_consistency"] == "3") != (provider == "oceanbase") {
			t.Fatal(params)
		}
		for product, version := range map[string]string{"mysql": "8.0.46", "oceanbase": "5.7.25-OceanBase_CE-v4.4.2.1"} {
			d.ServerVersion = version
			expectedClock := "CURRENT_TIMESTAMP(6)"
			if product == "oceanbase" {
				expectedClock = "SYSDATE(6)"
			}
			if got := WallClockSQL(&gorm.DB{Config: &gorm.Config{Dialector: d}}); got != expectedClock {
				t.Fatalf("clock on %s: %s", product, got)
			}
			if d.matches(provider) != (provider == product) {
				t.Fatalf("server %s, deployment %s", version, provider)
			}
		}
	}
}

func TestNowaitConflict(t *testing.T) {
	for _, version := range []string{"8.0.46", "5.7.25-OceanBase_CE-v4.4.2.1"} {
		db := &gorm.DB{Config: &gorm.Config{Dialector: &platformDialector{&dialect.Dialector{Config: &dialect.Config{ServerVersion: version}}}}}
		for _, code := range []uint16{3572, 1205, 1213, 1062, 2013} {
			err := fmt.Errorf("lock: %w", &driver.MySQLError{Number: code})
			want := code == 3572 || (code == 1205 && version != "8.0.46")
			if IsNowaitConflict(db, err) != want {
				t.Errorf("version %s code %d want busy=%v", version, code, want)
			}
		}
		if IsNowaitConflict(db, nil) || IsNowaitConflict(db, errors.New("Error 1205")) {
			t.Error("unexpected NOWAIT conflict")
		}
	}
}

type batchRow struct {
	ID        uint
	DeletedAt gorm.DeletedAt
}

func (batchRow) TableName() string { return "meta.meta_item" }

type deletionRow struct {
	Fingerprint string `gorm:"primaryKey"`
}

func (deletionRow) TableName() string { return "meta.object_index_deletions" }

func TestPrimaryBatchSQL(t *testing.T) {
	for _, version := range []string{"8.0.46", "5.7.25-OceanBase_CE-v4.4.2.1"} {
		dial, err := Dialector(database.Config{DBName: "meta"})
		if err != nil {
			t.Fatal(err)
		}
		d := dial.(*platformDialector)
		d.SkipInitializeWithVersion = true
		d.ServerVersion = version
		db, err := gorm.Open(d, &gorm.Config{DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true})
		if err != nil {
			t.Fatal(err)
		}
		pool, err := db.DB()
		if err != nil {
			t.Fatal(err)
		}
		defer pool.Close()
		table := "`meta`.`meta_item`"
		if version == "8.0.46" {
			table += " FORCE INDEX (PRIMARY)"
		}
		var prior []deletionRow
		lookup := database.PrimaryBatch(db, &deletionRow{}, []string{"abc", "def"}).Order("fingerprint").Clauses(clause.Locking{Strength: "UPDATE"}).Find(&prior)
		if sql := lookup.Statement.SQL.String(); lookup.Error != nil || !strings.Contains(sql, strings.Replace(table, "`meta_item`", "`object_index_deletions`", 1)+" WHERE `object_index_deletions`.`fingerprint` IN (?,?) ORDER BY fingerprint FOR UPDATE") {
			t.Fatalf("%s: %s %v", version, sql, lookup.Error)
		}
		batch := func() *gorm.DB { return database.PrimaryBatch(db, &batchRow{}, []uint{3, 5}).Where("tenant_id = ?", 7) }
		var rows []batchRow
		read := batch().Order("id").Clauses(clause.Locking{Strength: "UPDATE"}).Find(&rows)
		write := batch().Update("name", "new")
		timedRead := database.BatchStatementTimeout(batch(), 30*time.Second).Order("id").Clauses(clause.Locking{Strength: "UPDATE"}).Find(&rows)
		timedWrite := database.BatchStatementTimeout(batch(), 30*time.Second).Update("name", "new")
		for original, timed := range map[*gorm.DB]*gorm.DB{read: timedRead, write: timedWrite} {
			want := original.Statement.SQL.String()
			if database.IsOceanBase(db) {
				want = strings.Replace(want, " ", " /*+ QUERY_TIMEOUT(30000000) */ ", 1)
			}
			if timed.Error != nil || timed.Statement.SQL.String() != want {
				t.Fatalf("%s: %s, want %s: %v", version, timed.Statement.SQL.String(), want, timed.Error)
			}
		}
		if strings.Contains(batch().Find(&rows).Statement.SQL.String(), "QUERY_TIMEOUT") {
			t.Fatal("batch timeout escaped the single statement")
		}
		for _, q := range []*gorm.DB{read, write} {
			sql := q.Statement.SQL.String()
			if q.Error != nil || strings.Contains(sql, "FORCE INDEX") != (version == "8.0.46") || !strings.Contains(sql, table+" ") ||
				!strings.Contains(sql, "`id` IN (?,?)") || !strings.Contains(sql, "tenant_id = ?") ||
				!strings.Contains(sql, "`meta_item`.`deleted_at` IS NULL") ||
				(q == read && !strings.HasSuffix(sql, "ORDER BY id FOR UPDATE")) ||
				(q == write && !strings.HasPrefix(sql, "UPDATE "+table+" SET ")) {
				t.Fatalf("%s: %s %v", version, sql, q.Error)
			}
		}
	}
}

func TestOceanBaseRollbackRequired(t *testing.T) {
	dial, err := Dialector(database.Config{DBName: "common"})
	if err != nil {
		t.Fatal(err)
	}
	d := dial.(*platformDialector)
	state := [5]byte{'2', '5', '0', '0', '0'}
	rollback := &driver.MySQLError{Number: 6002, SQLState: state, Message: "transaction needs rollback"}
	d.ServerVersion = "8.0.46"
	if d.RequiresTransactionRollback(rollback) {
		t.Fatal("native MySQL matched OceanBase rollback")
	}
	d.ServerVersion = "5.7.25-OceanBase_CE-v4.4.2.1"
	if !d.RequiresTransactionRollback(fmt.Errorf("lock: %w", rollback)) {
		t.Fatal("missed wrapped OceanBase rollback")
	}
	for _, other := range []error{
		errors.New(rollback.Error()),
		errors.Join(rollback, errors.New("unknown transport outcome")),
		&driver.MySQLError{Number: 6002},
		&driver.MySQLError{Number: 1205, SQLState: state},
		&driver.MySQLError{Number: 1213, SQLState: state},
	} {
		if d.RequiresTransactionRollback(other) {
			t.Fatalf("matched %v", other)
		}
	}
}
