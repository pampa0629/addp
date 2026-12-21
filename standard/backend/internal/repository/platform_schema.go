package repository

import (
	_ "embed"
	"fmt"
	"strings"

	"github.com/addp/common/cleanup"
	"github.com/addp/common/infra/database"
	"github.com/addp/common/schema"
	"gorm.io/gorm"
)

const (
	postgresSchemaVersion = 2
	mysqlSchemaVersion    = 3
)

//go:embed tables.mysql.sql
var mysqlTables string

//go:embed foreign_keys.mysql.sql
var mysqlForeignKeys string

func standardMySQLVersion(db *gorm.DB) int64 {
	if database.IsOceanBase(db) {
		return 4
	}
	return mysqlSchemaVersion
}

func PrepareDatabase(db *gorm.DB) error {
	if err := schema.Require(db, "common", schema.CommonVersion); err != nil {
		return err
	}
	if db.Dialector.Name() == "mysql" {
		return schema.MigrateMySQLWithData(db, "standard", standardMySQLVersion(db), prepareMySQL, func(tx *gorm.DB, installed int64) error {
			if database.IsOceanBase(tx) && installed != 0 {
				return backfillRevisionIndex(tx)
			}
			if installed == 0 {
				return migrateMeasurementCatalog(tx)
			}
			return nil
		})
	}
	return schema.Migrate(db, "standard", postgresSchemaVersion, Migrate)
}

// RequireDatabase checks the installed Standard schema without performing DDL.
func RequireDatabase(db *gorm.DB) error {
	if db.Dialector.Name() == "mysql" {
		return schema.RequireMySQL(db, "standard", standardMySQLVersion(db))
	}
	return schema.Require(db, "standard", postgresSchemaVersion)
}

func prepareMySQL(db *gorm.DB) error {
	if err := cleanup.PrepareMySQLResultTable(db, "standard"); err != nil {
		return err
	}
	for _, statement := range strings.Split(strings.TrimSuffix(strings.TrimSpace(mysqlTables), ";"), ";") {
		if err := db.Exec(statement).Error; err != nil {
			return err
		}
	}
	// Circular draft pointers require both tables to exist first. MySQL DDL
	// commits individually, so a resumed installation skips installed keys.
	for _, stmt := range strings.Split(strings.TrimSpace(mysqlForeignKeys), "\n") {
		parts := strings.Fields(stmt)
		var present int
		if err := db.Raw("SELECT COUNT(*) FROM information_schema.referential_constraints WHERE constraint_schema=DATABASE() AND table_name=? AND constraint_name=?", parts[2], parts[5]).Row().Scan(&present); err != nil {
			return err
		}
		if present == 0 {
			if err := db.Exec(stmt).Error; err != nil {
				return err
			}
		}
	}
	triggers := []string{cleanup.MySQLResultUpdateGuard}
	var previous map[string]string
	if database.IsOceanBase(db) {
		if err := db.Exec(revisionIndexDDL).Error; err != nil {
			return err
		}
		previous = make(map[string]string)
		for _, r := range mysqlCatalogResources {
			byHeader := make(map[string]string)
			for _, stmt := range r.triggers() {
				header, body, _ := strings.Cut(stmt, " FOR EACH ROW\n")
				byHeader[header] = body
			}
			for _, stmt := range r.catalogTriggers(true) {
				header, _, _ := strings.Cut(stmt, " FOR EACH ROW\n")
				previous[stmt] = byHeader[header]
				triggers = append(triggers, stmt)
			}
		}
	} else {
		for _, r := range mysqlCatalogResources {
			triggers = append(triggers, r.triggers()...)
		}
		previous = previousCatalogDeletes(triggers)
	}
	if err := schema.PrepareMySQLCatalogFeed(db, "standard"); err != nil {
		return err
	}
	return schema.UpgradeMySQLTriggers(db, schema.MySQLCatalogTriggers("standard", triggers), previous)
}

// Only root deletes used the old physical order. Other body or account drift
// must still fail the normal deployment check.
func previousCatalogDeletes(triggers []string) map[string]string {
	previous := make(map[string]string)
	for _, stmt := range triggers {
		_, rest, _ := strings.Cut(stmt, "\nAFTER DELETE ON ")
		_, body, ok := strings.Cut(rest, " FOR EACH ROW\n")
		if ok && strings.Contains(body, "ORDER BY c.feed_seq DESC") {
			previous[stmt] = strings.Replace(body, "ORDER BY c.feed_seq DESC", "ORDER BY c.id DESC", 1)
		}
	}
	return previous
}

type mysqlCatalogResource struct{ kind, root, revisions, owner string }

var mysqlCatalogResources = []mysqlCatalogResource{
	{"element", "elements", "element_revisions", "element_id"},
	{"metric", "metric_definitions", "metric_definition_revisions", "metric_definition_id"},
	{"code_set", "code_sets", "code_set_revisions", "code_set_id"},
	{"glossary", "glossaries", "glossary_revisions", "glossary_id"},
	{"document", "documents", "document_revisions", "document_id"},
}

// All identifiers here belong to the five module-owned tables above. Each
// change is appended inside the same transaction as the source mutation.
func (r mysqlCatalogResource) triggers() []string {
	return r.catalogTriggers(false)
}

func (r mysqlCatalogResource) catalogTriggers(indexed bool) []string {
	result := []string{}
	for _, event := range []string{"INSERT", "UPDATE"} {
		body := fmt.Sprintf(`BEGIN
 IF NEW.status='published' AND EXISTS (
     SELECT 1 FROM %s v WHERE v.%s=NEW.%s AND v.id<>NEW.id AND v.status='published'
       AND (v.effective_to IS NULL OR NEW.effective_from<v.effective_to)
       AND (NEW.effective_to IS NULL OR v.effective_from<NEW.effective_to)
 ) THEN SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='published %s revision effective intervals overlap'; END IF;
END`, r.revisions, r.owner, r.owner, r.kind)
		if indexed {
			// Serialize publication on the stable resource even if no previous
			// interval exists. The locking read sees the preceding commit.
			body = fmt.Sprintf(`BEGIN
 DECLARE locked_id BIGINT;
 IF NEW.status='published' THEN
   SELECT id INTO locked_id FROM %[1]s WHERE id=NEW.%[2]s FOR UPDATE;
   IF EXISTS (SELECT 1 FROM catalog_revision_index v WHERE v.source_type='%[3]s' AND v.source_identity=NEW.%[2]s
      AND v.id<>NEW.id AND v.status='published'
      AND (v.effective_to IS NULL OR NEW.effective_from<v.effective_to)
      AND (NEW.effective_to IS NULL OR v.effective_from<NEW.effective_to) FOR UPDATE)
   THEN SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='published %[3]s revision effective intervals overlap'; END IF;
 END IF;
END`, r.root, r.owner, r.kind)
		}
		result = append(result, mysqlStandardTrigger("interval", "BEFORE", event, r.revisions, body))
	}
	for _, table := range []string{r.root, r.revisions} {
		for _, event := range []string{"INSERT", "UPDATE", "DELETE"} {
			ref := "NEW."
			if event == "DELETE" {
				ref = "OLD."
			}
			body := ""
			if table == r.root && event == "DELETE" {
				body = fmt.Sprintf(`INSERT INTO catalog_resource_changes (tenant_id,source_type,source_identity,operation,resource_version,snapshot,observed_at)
 VALUES (OLD.tenant_id,'%[1]s',OLD.id,'missing',OLD.version,
 JSON_MERGE_PATCH(COALESCE((SELECT c.snapshot FROM catalog_resource_changes c WHERE c.tenant_id=OLD.tenant_id AND c.source_type='%[1]s' AND c.source_identity=OLD.id ORDER BY c.feed_seq DESC LIMIT 1),JSON_OBJECT('name',OLD.code)),
 JSON_MERGE_PATCH(JSON_OBJECT(),JSON_OBJECT('code',OLD.code,'object_kind','%[1]s','scope_type',OLD.scope_type,'domain_id',CAST(OLD.owner_domain_id AS CHAR)))),CURRENT_TIMESTAMP(6))`, r.kind)
			} else {
				id := ref + "id"
				if table == r.revisions {
					id = ref + r.owner
				}
				body = r.upsertSnapshot(id, indexed, table == r.root)
			}
			if indexed {
				body = r.withRevisionIndex(table, event, body)
			}
			result = append(result, mysqlStandardTrigger("catalog", "AFTER", event, table, body))
		}
	}
	return result
}

func mysqlStandardTrigger(purpose, when, event, table, body string) string {
	return fmt.Sprintf("CREATE TRIGGER IF NOT EXISTS %s_%s_%s\n%s %s ON %s FOR EACH ROW\n%s", purpose, table, strings.ToLower(event), when, event, table, body)
}

func (r mysqlCatalogResource) completeness() string {
	complete := "LENGTH(TRIM(v.name))>0"
	switch r.kind {
	case "code_set":
		complete += " AND LENGTH(TRIM(v.description))>0"
	case "document":
	default:
		complete += " AND LENGTH(TRIM(v.definition))>0"
	}
	return complete
}

func (r mysqlCatalogResource) upsertSnapshot(id string, indexed, rootEvent bool) string {
	complete := r.completeness()
	extra := ""
	root, revisions, owner := r.root, r.revisions, r.owner
	if indexed {
		complete = "v.definition_complete=1"
		revisions = "catalog_revision_index"
		owner = "source_identity"
		if rootEvent {
			category := ""
			if r.kind == "metric" {
				category = ",NEW.category_id AS category_id"
			}
			root = "(SELECT NEW.id AS id,NEW.tenant_id AS tenant_id,NEW.scope_type AS scope_type,NEW.code AS code,NEW.lifecycle_state AS lifecycle_state,NEW.version AS version,NEW.owner_domain_id AS owner_domain_id" + category + ")"
		}
	}
	if r.kind == "element" || r.kind == "metric" {
		extra += ", 'unit_id',CAST(v.unit_id AS CHAR)"
	}
	if r.kind == "metric" {
		extra += ", 'category_id',CAST(s.category_id AS CHAR), 'metric_type',v.metric_type"
	}
	current := func(alias string) string {
		return "s.lifecycle_state='active' AND " + alias + ".status='published' AND " + alias + ".effective_from<=CURRENT_TIMESTAMP(6) AND (" + alias + ".effective_to IS NULL OR " + alias + ".effective_to>CURRENT_TIMESTAMP(6))"
	}
	filter, candidate := "", ""
	if indexed {
		filter = "v.source_type='" + r.kind + "' AND v.source_identity=s.id AND "
		candidate = "cand.source_type='" + r.kind + "' AND "
	}
	return fmt.Sprintf(`INSERT INTO catalog_resource_changes (tenant_id,source_type,source_identity,operation,resource_version,snapshot,observed_at)
 SELECT s.tenant_id,'%[1]s',s.id,'upsert',s.version,
 JSON_MERGE_PATCH(JSON_OBJECT(), JSON_OBJECT(
   'name',COALESCE(v.name,s.code),'code',s.code,'object_kind','%[1]s','lifecycle_state',s.lifecycle_state,'scope_type',s.scope_type,
   'domain_id',CAST(s.owner_domain_id AS CHAR),'revision_id',CAST(v.id AS CHAR),'revision_no',v.revision_no,'revision_status',v.status,
   'is_current',JSON_EXTRACT(IF(%[2]s,'true','false'),'$'),
   'definition_complete',JSON_EXTRACT(IF(%[3]s,'true','false'),'$')%[4]s)), CURRENT_TIMESTAMP(6)
 FROM %[5]s s LEFT JOIN %[6]s v ON %[10]sv.id=(
   SELECT cand.id FROM %[6]s cand WHERE %[11]scand.%[7]s=s.id ORDER BY (%[8]s) DESC,cand.revision_no DESC LIMIT 1)
 WHERE s.id=%[9]s`, r.kind, current("v"), complete, extra, root, revisions, owner, current("cand"), id, filter, candidate)
}

// OceanBase rejects reads of the triggering table (1442). Keep only the
// fields needed to check intervals and choose a Catalog snapshot. Revisions
// remain authoritative, including on a resumed upgrade.
const revisionIndexDDL = `CREATE TABLE IF NOT EXISTS catalog_revision_index (
 source_type VARCHAR(16) NOT NULL, source_identity BIGINT NOT NULL, id BIGINT NOT NULL,
 revision_no BIGINT NOT NULL, status VARCHAR(20) NOT NULL, name VARCHAR(200) NOT NULL,
 effective_from DATETIME(6), effective_to DATETIME(6), definition_complete BOOLEAN NOT NULL,
 unit_id BIGINT, metric_type VARCHAR(20),
 PRIMARY KEY(source_type,source_identity,id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin`

func (r mysqlCatalogResource) indexInsert(backfill bool) string {
	unit, metric := "NULL", "NULL"
	if r.kind == "element" || r.kind == "metric" {
		unit = "v.unit_id"
	}
	if r.kind == "metric" {
		metric = "v.metric_type"
	}
	values := fmt.Sprintf("'%s',v.%s,v.id,v.revision_no,v.status,v.name,v.effective_from,v.effective_to,IF(%s,1,0),%s,%s", r.kind, r.owner, r.completeness(), unit, metric)
	const insert = "INSERT INTO catalog_revision_index (source_type,source_identity,id,revision_no,status,name,effective_from,effective_to,definition_complete,unit_id,metric_type) "
	if backfill {
		return insert + "SELECT " + values + " FROM " + r.revisions + " v"
	}
	return insert + "VALUES (" + strings.ReplaceAll(values, "v.", "NEW.") + ")"
}

func backfillRevisionIndex(tx *gorm.DB) error {
	for _, r := range mysqlCatalogResources {
		if err := tx.Exec(r.indexInsert(true)).Error; err != nil {
			return err
		}
	}
	return nil
}

func (r mysqlCatalogResource) withRevisionIndex(table, event, snapshot string) string {
	if table == r.root {
		if event != "DELETE" {
			return snapshot
		}
		return "BEGIN\n DELETE FROM catalog_revision_index WHERE source_type='" + r.kind + "' AND source_identity=OLD.id;\n " + snapshot + ";\nEND"
	}
	body := "BEGIN\n"
	if event != "INSERT" {
		body += fmt.Sprintf(" DELETE FROM catalog_revision_index WHERE source_type='%s' AND source_identity=OLD.%s AND id=OLD.id;\n", r.kind, r.owner)
	}
	if event != "DELETE" {
		body += " " + r.indexInsert(false) + ";\n"
	}
	return body + " " + snapshot + ";\nEND"
}
