package service

import (
	"context"
	"database/sql"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/addp/common/client"
	"github.com/addp/common/engine/plugin"
	mysqlprovider "github.com/addp/common/engine/plugins/mysql"
	"github.com/go-sql-driver/mysql"
)

func TestMySQLCDCTargetRegistrar(t *testing.T) {
	if os.Getenv("ADDP_TEST_MYSQL_CDC_REGISTRATION") != "1" {
		t.Skip("requires the disposable System MySQL gate")
	}
	ctx := context.Background()
	dir := t.TempDir()
	const user = "cdc_worker"
	const password = "worker-test-only"
	host, port := os.Getenv("ADDP_TEST_MYSQL_HOST"), os.Getenv("ADDP_TEST_MYSQL_PORT")
	conn := plugin.ConnectionInfo{"host": host, "port": port, "user": user, "password": password}
	base := client.ApprovedCDCTarget{TenantID: 3, TaskID: 7, EngineID: 17, EngineVersion: 2, Revision: 2, Namespace: "cdc_business", Table: "orders",
		ApplyIdentity: "9d1e190a-283f-4fb2-8373-83741fe2d0e3", DefinitionHash: strings.Repeat("a", 64), ExpiresAt: time.Now().UTC().Add(time.Hour).Truncate(time.Microsecond)}
	register := func(b client.ApprovedCDCTarget) error { return RegisterMySQLCDCTarget(ctx, dir, conn, &b) }
	if err := register(base); err == nil {
		t.Fatal("used worker credentials when the registrar was absent")
	}
	key := filepath.Join(dir, "3-17-2.json")
	if err := os.WriteFile(key, []byte(`{"user":"cdc_worker","password":"worker-test-only"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := register(base); err == nil {
		t.Fatal("accepted the worker as registrar")
	}
	if err := os.WriteFile(key, []byte(`{"user":"cdc_registrar","password":"registrar-test-only"}`), 0600); err != nil {
		t.Fatal(err)
	}
	registrar, err := mysqlprovider.OpenCDCIdentity(dir, base.TenantID, base.EngineID, base.EngineVersion, base.Namespace, conn)
	if err != nil {
		t.Fatal(err)
	}
	defer registrar.Close()
	if _, err := registrar.ExecContext(ctx, "INSERT INTO _addp_transfer_cdc_approvals (innodb_table_id) VALUES(123)"); err == nil {
		t.Fatal("registrar could supply physical table identity")
	} else {
		var denied *mysql.MySQLError
		if !errors.As(err, &denied) || denied.Number != 1143 {
			t.Fatalf("expected column privilege denial, got %v", err)
		}
	}
	refresh := func(b client.ApprovedCDCTarget) error { return RefreshMySQLCDCTarget(ctx, dir, conn, &b) }
	if err := refresh(base); err == nil {
		t.Fatal("worker claim recreated a missing binding")
	}
	if err := register(base); err != nil {
		t.Fatal(err)
	}
	if err := register(base); err != nil {
		t.Fatalf("idempotent registration: %v", err)
	}
	for _, change := range []func(*client.ApprovedCDCTarget){
		func(b *client.ApprovedCDCTarget) { b.Revision-- },
		func(b *client.ApprovedCDCTarget) { b.TaskID++ },
		func(b *client.ApprovedCDCTarget) { b.Table = "Orders"; b.Revision++ },
		func(b *client.ApprovedCDCTarget) { b.ExpiresAt = b.ExpiresAt.Add(time.Hour) },
		func(b *client.ApprovedCDCTarget) { b.Revision++; b.ExpiresAt = time.Now().UTC().Add(-time.Minute) },
		func(b *client.ApprovedCDCTarget) { b.EngineVersion++ },
	} {
		input := base
		change(&input)
		if err := register(input); err == nil {
			t.Fatalf("accepted mismatched approval: %+v", input)
		}
	}
	// Simulate expiry by the target's clock without a sleep or a shared database.
	if _, err := registrar.ExecContext(ctx, "UPDATE _addp_transfer_cdc_approvals SET expires_at=UTC_TIMESTAMP(6)-INTERVAL 1 SECOND WHERE apply_identity=?", base.ApplyIdentity); err != nil {
		t.Fatal(err)
	}
	invalid := base
	invalid.Revision++
	invalid.Table = "Orders"
	if err := refresh(invalid); err == nil || refresh(base) == nil {
		t.Fatal("accepted a renamed table or changed expiry at the same revision")
	}
	current := base
	current.Revision++
	current.ExpiresAt = current.ExpiresAt.Add(time.Hour)
	if err := refresh(current); err != nil {
		t.Fatal(err)
	}
	var persisted bool
	if err := registrar.QueryRowContext(ctx, "SELECT revision=? AND expires_at=? AND expires_at>UTC_TIMESTAMP(6) FROM _addp_transfer_cdc_approvals WHERE apply_identity=?", current.Revision, current.ExpiresAt, current.ApplyIdentity).Scan(&persisted); err != nil || !persisted {
		t.Fatalf("renewal not stored: %v", err)
	}
	if err := refresh(current); err != nil || refresh(base) == nil {
		t.Fatal("renewal is not idempotent or accepted a stale revision")
	}
	current.Revision++
	if err := register(current); err != nil {
		t.Fatal(err)
	}
	if err := register(base); err == nil {
		t.Fatal("older approval replaced renewal")
	}
	cfg := mysql.NewConfig()
	cfg.User, cfg.Passwd, cfg.Net, cfg.Addr, cfg.DBName = user, password, "tcp", net.JoinHostPort(host, port), base.Namespace
	worker, err := sql.Open("mysql", cfg.FormatDSN())
	if err != nil {
		t.Fatal(err)
	}
	defer worker.Close()
	if err := worker.PingContext(ctx); err != nil {
		t.Fatal(err)
	}
	_, err = worker.ExecContext(ctx, "UPDATE _addp_transfer_cdc_approvals SET revision=90 WHERE apply_identity=?", base.ApplyIdentity)
	var diagnostic *mysql.MySQLError
	if !errors.As(err, &diagnostic) || diagnostic.Number != 1142 {
		t.Fatalf("expected MySQL privilege denial, got %v", err)
	}
	if conn["user"] != user || conn["password"] != password {
		t.Fatal("registrar modified the worker connection")
	}
}
