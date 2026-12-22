package repository

import (
	"database/sql"
	"testing"

	"gorm.io/driver/postgres"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestRuntimePoolReusesIAMBursts(t *testing.T) {
	for _, tc := range []struct {
		name string
		idle int
	}{{"postgres", 8}, {"sqlite", 4}} {
		t.Run(tc.name, func(t *testing.T) {
			pool, err := sql.Open("sqlite3", ":memory:")
			if err != nil {
				t.Fatal(err)
			}
			defer pool.Close()
			// The dialect selects the policy. Use the same local database/sql pool
			// for both so the test only counts actual checkouts and idle closes.
			var dialect gorm.Dialector = sqlite.Dialector{Conn: pool}
			if tc.name == "postgres" {
				dialect = postgres.New(postgres.Config{Conn: pool})
			}
			db, err := gorm.Open(dialect, &gorm.Config{})
			if err != nil {
				t.Fatal(err)
			}
			if err := configureRuntimePool(db); err != nil {
				t.Fatal(err)
			}
			var held [9]*sql.Conn
			for i := range held {
				held[i], err = pool.Conn(t.Context())
				if err != nil {
					t.Fatal(err)
				}
			}
			for _, c := range held {
				if err := c.Close(); err != nil {
					t.Fatal(err)
				}
			}
			if s := pool.Stats(); s.MaxOpenConnections != 0 || s.Idle != tc.idle || s.MaxIdleClosed != int64(len(held)-tc.idle) {
				t.Fatalf("unexpected reuse or active limit: %+v", s)
			}
		})
	}
}
