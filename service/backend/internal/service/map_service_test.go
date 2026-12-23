package service

import (
	"errors"
	"testing"

	"github.com/addp/service/internal/models"
	"github.com/addp/service/internal/repository"
	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestMapNameConflictUsesTheActualDatabaseIndex(t *testing.T) {
	for _, tt := range []struct {
		name string
		err  error
		want bool
	}{
		{"postgres map name", &pgconn.PgError{Code: "23505", ConstraintName: "idx_service_map_services_name"}, true},
		{"postgres other constraint", &pgconn.PgError{Code: "23505", ConstraintName: "map_services_pkey"}, false},
		{"mysql qualified map name", &mysql.MySQLError{Number: 1062, Message: "Duplicate entry 'china' for key 'map_services.idx_map_services_name'"}, true},
		{"mysql unqualified map name", &mysql.MySQLError{Number: 1062, Message: "Duplicate entry 'china' for key 'idx_map_services_name'"}, true},
		{"OceanBase name", &mysql.MySQLError{Number: 1062, Message: "Duplicate entry 'china' for key 'idx_map_services_name'\n[10.0.0.1:2882] [timestamp] [query]"}, true},
		{"other table", &mysql.MySQLError{Number: 1062, Message: "Duplicate entry 'china' for key 'other.idx_map_services_name'"}, false},
		{"mysql text is not a duplicate", &mysql.MySQLError{Number: 1146, Message: "Table 'idx_map_services_name'"}, false},
		{"translated duplicate", gorm.ErrDuplicatedKey, true},
		{"unrelated error", errors.New("idx_map_services_name"), false},
		{"no error", nil, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := mapNameConflict(tt.err); got != tt.want {
				t.Fatalf("mapNameConflict = %t, want %t", got, tt.want)
			}
		})
	}
}

func TestMapRestoreRejectsStaleSourceRevisionBeforeRemoteWrite(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := db.Exec("ATTACH DATABASE ':memory:' AS service").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TABLE service.map_services AS SELECT 1 AS version, 1 AS id, 7 AS tenant_id, 3 AS owner_membership_id,
		'alias' AS remote_name, 'current' AS source_revision, TRUE AS published, TRUE AS offline`).Error; err != nil {
		t.Fatal(err)
	}
	ctx := repository.WithActor(t.Context(), models.ServiceActor{Tenant: 7, Principal: 1, Membership: 3})
	expected := models.MapService{ID: 1, Version: 1, TenantID: 7, RemoteName: "alias", SourceRevision: "stale", Published: true, Offline: true}
	_, err = (&MapService{db: db}).changePublication(ctx, 1, expected, func() error {
		t.Fatal("stale source binding reached the remote engine")
		return nil
	})
	if !errors.Is(err, ErrMapInProgress) {
		t.Fatalf("changed source revision: %v", err)
	}
}
