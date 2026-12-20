package schema

import (
	"fmt"
	"strings"

	"gorm.io/gorm"
)

// Each owner has one feed shared by all its resource types. Only the log insert
// allocates a position, including inserts issued by another trigger or a bulk
// statement. The tenant row remains locked until the source transaction ends.
func catalogLog(owner string) (string, error) {
	switch owner {
	case "meta":
		return "data_item_changes", nil
	case "model", "standard", "service", "develop", "workbench":
		return "catalog_resource_changes", nil
	}
	return "", fmt.Errorf("unknown catalog feed owner %q", owner)
}

// PreparePostgresCatalogFeed runs under the owner's migration lock and transaction.
// Keep historical cursors and versions, including gaps. Never seed from physical
// IDs after cutover: a subsequent writer may have allocated an unrelated ID.
func PreparePostgresCatalogFeed(tx *gorm.DB, owner string) error {
	log, err := catalogLog(owner)
	if err != nil {
		return err
	}
	for _, stmt := range postgresFeedDDL(owner, log) {
		if err := tx.Exec(stmt).Error; err != nil {
			return fmt.Errorf("prepare %s catalog sequence: %w", owner, err)
		}
	}
	return nil
}

func postgresFeedDDL(owner, log string) []string {
	table := owner + "." + log
	position := owner + ".catalog_feed_position"
	function := owner + ".assign_catalog_feed_seq()"
	ddl := []string{
		"CREATE TABLE IF NOT EXISTS " + position + " (tenant_id BIGINT PRIMARY KEY, last_seq BIGINT NOT NULL CHECK (last_seq>0))",
		"ALTER TABLE " + table + " ADD COLUMN IF NOT EXISTS feed_seq BIGINT CHECK (feed_seq>0)",
		"UPDATE " + table + " SET feed_seq=id WHERE feed_seq IS NULL",
		"INSERT INTO " + position + " AS p (tenant_id,last_seq) SELECT tenant_id,MAX(feed_seq) FROM " + table + " GROUP BY tenant_id ON CONFLICT (tenant_id) DO UPDATE SET last_seq=GREATEST(p.last_seq,EXCLUDED.last_seq) WHERE p.last_seq<EXCLUDED.last_seq",
		"ALTER TABLE " + table + " ALTER COLUMN feed_seq SET NOT NULL",
		"CREATE UNIQUE INDEX IF NOT EXISTS uq_catalog_feed_seq ON " + table + " (tenant_id,feed_seq)",
		`CREATE OR REPLACE FUNCTION ` + function + ` RETURNS trigger LANGUAGE plpgsql SECURITY INVOKER SET search_path = pg_catalog, pg_temp AS $feed$
BEGIN
 INSERT INTO ` + position + ` AS p (tenant_id,last_seq) VALUES (NEW.tenant_id,1)
 ON CONFLICT (tenant_id) DO UPDATE SET last_seq=p.last_seq+1
 RETURNING last_seq INTO NEW.feed_seq;
 RETURN NEW;
END;
$feed$`,
		"DROP TRIGGER IF EXISTS assign_catalog_feed_seq ON " + table,
		"CREATE TRIGGER assign_catalog_feed_seq BEFORE INSERT ON " + table + " FOR EACH ROW EXECUTE FUNCTION " + function,
	}
	if needsLatestFeedIndex(owner) {
		ddl = append(ddl, "CREATE INDEX IF NOT EXISTS idx_catalog_feed_latest ON "+table+" (tenant_id,source_type,source_identity,feed_seq DESC)")
	}
	for _, name := range retiredFeedIndexes(owner) {
		ddl = append(ddl, "DROP INDEX IF EXISTS "+owner+"."+name)
	}
	return ddl
}

// Retire only the owner-defined physical-ID paging indexes. The four
// latest-version readers also replace their old source lookup index.
func retiredFeedIndexes(owner string) []string {
	switch owner {
	case "meta":
		return []string{"idx_data_item_changes_tenant_cursor"}
	case "model":
		return []string{"idx_model_catalog_changes_tenant_cursor"}
	default:
		prefix := "idx_" + owner + "_catalog_changes_"
		return []string{prefix + "tenant_id", prefix + "source"}
	}
}

func needsLatestFeedIndex(owner string) bool {
	return owner == "standard" || owner == "develop" || owner == "service" || owner == "workbench"
}

// MySQLCatalogTriggers also feeds the deployment DBA handoff when the
// installation account cannot create triggers. Keep the allocator first.
func MySQLCatalogTriggers(owner string, capture []string) []string {
	log, err := catalogLog(owner)
	if err != nil {
		panic(err)
	} // fixed owner names from the installation code
	return append([]string{`CREATE TRIGGER IF NOT EXISTS assign_catalog_feed_seq
BEFORE INSERT ON ` + log + ` FOR EACH ROW
BEGIN
 DECLARE assigned BIGINT;
 INSERT INTO catalog_feed_position (tenant_id,last_seq) VALUES (NEW.tenant_id,1)
 ON DUPLICATE KEY UPDATE last_seq=last_seq+1;
 SELECT last_seq INTO assigned FROM catalog_feed_position WHERE tenant_id=NEW.tenant_id FOR UPDATE;
 SET NEW.feed_seq=assigned;
END`}, capture...)
}

// PrepareMySQLCatalogFeed runs with writes paused, before trigger installation.
// Each DDL may commit separately. Interrupted upgrades only fill unassigned
// positions, never renumber an assigned row or decrease the tenant high water.
func PrepareMySQLCatalogFeed(db *gorm.DB, owner string) error {
	table, err := catalogLog(owner)
	if err != nil {
		return err
	}
	if err := db.Exec("CREATE TABLE IF NOT EXISTS catalog_feed_position (tenant_id BIGINT PRIMARY KEY, last_seq BIGINT NOT NULL CHECK (last_seq>0)) ENGINE=InnoDB").Error; err != nil {
		return err
	}
	var columns, nullable, invalid int
	if err := db.Raw(`SELECT COUNT(*),COALESCE(SUM(is_nullable='YES'),0),COALESCE(SUM(data_type <> 'bigint' OR column_type LIKE '%unsigned%'),0)
 FROM information_schema.columns WHERE table_schema=DATABASE() AND table_name=? AND column_name='feed_seq'`, table).Row().Scan(&columns, &nullable, &invalid); err != nil {
		return err
	}
	if invalid != 0 {
		return fmt.Errorf("invalid %s.feed_seq column", table)
	}
	if columns == 0 {
		if err := db.Exec("ALTER TABLE " + table + " ADD COLUMN feed_seq BIGINT NULL").Error; err != nil {
			return err
		}
	}
	const check = "ck_catalog_feed_seq"
	var installed int
	if err := db.Raw(`SELECT COUNT(*) FROM information_schema.table_constraints
 WHERE constraint_schema=DATABASE() AND table_name=? AND constraint_name=? AND constraint_type='CHECK'`, table, check).Row().Scan(&installed); err != nil {
		return err
	}
	change := ""
	if columns == 0 || nullable != 0 {
		if err := db.Exec("UPDATE " + table + " SET feed_seq=id WHERE feed_seq IS NULL").Error; err != nil {
			return err
		}
		change = "MODIFY COLUMN feed_seq BIGINT NOT NULL DEFAULT 0"
	}
	if err := applyCheckedColumn(db, table, change, check, "feed_seq > 0", installed != 0); err != nil {
		return err
	}
	if err := db.Exec("INSERT INTO catalog_feed_position (tenant_id,last_seq) SELECT tenant_id,MAX(feed_seq) FROM " + table + " GROUP BY tenant_id ON DUPLICATE KEY UPDATE last_seq=GREATEST(last_seq,VALUES(last_seq))").Error; err != nil {
		return err
	}
	if err := ensureFeedIndex(db, table, "uq_catalog_feed_seq", "tenant_id,feed_seq", true); err != nil {
		return err
	}
	if needsLatestFeedIndex(owner) {
		if err := ensureFeedIndex(db, table, "idx_catalog_feed_latest", "tenant_id,source_type,source_identity,feed_seq", false); err != nil {
			return err
		}
	}
	for _, name := range retiredFeedIndexes(owner) {
		var present int
		if err := db.Raw("SELECT COUNT(*) FROM information_schema.statistics WHERE table_schema=DATABASE() AND table_name=? AND index_name=? AND non_unique=1", table, name).Row().Scan(&present); err != nil {
			return err
		}
		if present > 0 {
			if err := db.Exec("DROP INDEX " + name + " ON " + table).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

func ensureFeedIndex(db *gorm.DB, table, name, columns string, unique bool) error {
	var actual string
	var nonUnique int
	if err := db.Raw(`SELECT COALESCE(GROUP_CONCAT(column_name ORDER BY seq_in_index SEPARATOR ','),''),COALESCE(MAX(non_unique),0)
 FROM information_schema.statistics WHERE table_schema=DATABASE() AND table_name=? AND index_name=?`, table, name).Row().Scan(&actual, &nonUnique); err != nil {
		return err
	}
	if actual != "" {
		if !strings.EqualFold(actual, columns) || (nonUnique == 0) != unique {
			return fmt.Errorf("unexpected catalog index %s.%s", table, name)
		}
		return nil
	}
	kind := ""
	if unique {
		kind = "UNIQUE "
	}
	return db.Exec("CREATE " + kind + "INDEX " + name + " ON " + table + " (" + columns + ")").Error
}
