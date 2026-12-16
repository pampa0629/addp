package service

import (
	"errors"
	"testing"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgconn"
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
