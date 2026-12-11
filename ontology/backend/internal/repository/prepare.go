package repository

import (
	_ "embed"
	"strings"

	"github.com/addp/common/infra/database"
	"github.com/addp/common/schema"
	"gorm.io/gorm"
)

//go:embed tables.mysql.sql
var mysqlTables string

//go:embed guards.mysql.sql
var mysqlGuards string

func PrepareDatabase(db *gorm.DB) error {
	if db.Dialector.Name() != "mysql" {
		return Migrate(db)
	}
	if err := schema.Require(db, "common", schema.CommonVersion); err != nil {
		return err
	}
	return schema.MigrateMySQL(db, "ontology", SchemaVersion, func(conn *gorm.DB) error {
		ddl, err := database.RenderMySQLDDL(conn, mysqlTables)
		if err != nil {
			return err
		}
		for _, stmt := range strings.Split(strings.TrimSuffix(strings.TrimSpace(ddl), ";"), ";") {
			if err := conn.Exec(stmt).Error; err != nil {
				return err
			}
		}
		// Heads and projections refer to each other. Install the three back references after all tables exist.
		for _, fk := range []struct{ table, name, definition string }{
			{"ontologies", "active_projection", `CONSTRAINT active_projection FOREIGN KEY (tenant_id, ontology_id, active_revision, active_generation) REFERENCES projections(tenant_id, ontology_id, revision, generation)`},
			{"platform_capabilities", "platform_active_reference", `CONSTRAINT platform_active_reference FOREIGN KEY (capability, active_revision, active_generation) REFERENCES platform_projections(capability, revision, generation)`},
			{"platform_capabilities", "platform_publish_reference", `CONSTRAINT platform_publish_reference FOREIGN KEY (capability, publish_generation) REFERENCES platform_projections(capability, generation)`},
		} {
			var count int64
			if err := conn.Raw("SELECT COUNT(*) FROM information_schema.REFERENTIAL_CONSTRAINTS WHERE CONSTRAINT_SCHEMA=DATABASE() AND TABLE_NAME=? AND CONSTRAINT_NAME=?", fk.table, fk.name).Scan(&count).Error; err != nil {
				return err
			}
			if count == 0 {
				if err := conn.Exec("ALTER TABLE " + fk.table + " ADD " + fk.definition).Error; err != nil {
					return err
				}
			}
		}
		if database.IsOceanBase(conn) {
			if err := prepareOceanBaseEventSequences(conn); err != nil {
				return err
			}
		}
		guards, err := database.RenderMySQLDDL(conn, mysqlGuards)
		if err != nil {
			return err
		}
		return schema.CheckMySQLTriggers(conn, strings.Split(strings.TrimSuffix(strings.TrimSpace(guards), "$$"), "$$\n\n"))
	})
}

func prepareOceanBaseEventSequences(db *gorm.DB) error {
	// OceanBase fills AUTO_INCREMENT before the insert guard. Explicit
	// sequences let the same guard reject caller-supplied IDs before allocation.
	procedure := `CREATE PROCEDURE IF NOT EXISTS assign_event_id(IN stream_name VARCHAR(32), OUT assigned_id BIGINT)
BEGIN
    CASE stream_name
`
	for _, stream := range []string{"revision_events", "projection_events", "platform_revision_events", "platform_projection_events"} {
		sequence := stream + "_seq"
		if err := db.Exec("CREATE SEQUENCE IF NOT EXISTS " + sequence + " START WITH 1 INCREMENT BY 1 NOCACHE ORDER").Error; err != nil {
			return err
		}
		procedure += "        WHEN '" + stream + "' THEN SELECT " + sequence + ".NEXTVAL INTO assigned_id FROM DUAL;\n"
	}
	return db.Exec(procedure + "    END CASE;\nEND").Error
}
