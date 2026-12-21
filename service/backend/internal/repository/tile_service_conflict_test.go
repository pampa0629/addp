package repository

import (
	"errors"
	"testing"

	commonapi "github.com/addp/common/api"
	"github.com/addp/service/internal/models"
	"github.com/go-sql-driver/mysql"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestTileServiceNameConflict(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var failure error
	if err := db.Callback().Create().Before("gorm:create").Register("test:duplicate", func(tx *gorm.DB) { tx.AddError(failure) }); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"unique_tile_service_name", "tile_services.unique_tile_service_name", "other.unique_tile_service_name", "PRIMARY"} {
		failure = &mysql.MySQLError{Number: 1062, Message: "Duplicate entry 'tile' for key '" + key + "'\n[10.0.0.1:2882] [timestamp] [query]"}
		want := key == "unique_tile_service_name" || key == "tile_services.unique_tile_service_name"
		if err := NewTileServiceRepository(db).CreateService(&models.TileService{}); errors.Is(err, commonapi.ErrConflict) != want || (!want && err != failure) {
			t.Errorf("key %s: %v", key, err)
		}
	}
}
