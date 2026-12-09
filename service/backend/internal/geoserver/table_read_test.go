package geoserver

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/addp/common/dbbridge"
	geo "github.com/addp/common/engine/plugins/geoserver"
	"github.com/addp/common/models"
	"github.com/jackc/pgx/v5"
)

func TestGeoServerTableReadAgainstPostgres(t *testing.T) {
	dsn := os.Getenv("SERVICE_POSTGRES_TEST_DSN")
	if dsn == "" {
		t.Skip("requires Service PostgreSQL gate")
	}
	ctx := t.Context()
	owner, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close(ctx)
	id := strconv.FormatInt(time.Now().UnixNano(), 10)
	schema, reader := "map_src_"+id, "map_read_"+id
	run := func(query string) {
		t.Helper()
		if _, err := owner.Exec(ctx, query); err != nil {
			t.Fatal(err)
		}
	}
	run("CREATE EXTENSION IF NOT EXISTS postgis")
	run("CREATE ROLE " + reader + " LOGIN")
	defer run("DROP ROLE " + reader)
	defer run("DROP OWNED BY " + reader)
	run("CREATE SCHEMA " + schema)
	defer run("DROP SCHEMA " + schema + " CASCADE")
	run("CREATE TABLE " + schema + ".railway (route geometry(LineString,32650)); CREATE TABLE " + schema + ".station (position geometry); CREATE TABLE " + schema + ".notes (message text)")
	// Use the same administrator installer and private import file as deployment.
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	password, _ := u.User.Password()
	u.User = url.User(u.User.Username())
	output := filepath.Join(t.TempDir(), "delegation.json")
	install := exec.CommandContext(ctx, "python3", "setup_delegation.py",
		"--engine-id", "43", "--source-engine-id", "2", "--reader", reader, "--schema", schema, "--output", output)
	install.Env = append(os.Environ(), "PGHOST="+u.Hostname(), "PGPORT="+u.Port(), "PGUSER="+u.User.Username(),
		"PGDATABASE="+strings.TrimPrefix(u.Path, "/"), "PGPASSWORD="+password, "PGSSLMODE="+u.Query().Get("sslmode"))
	if out, err := install.CombinedOutput(); err != nil {
		t.Fatalf("install delegation: %v: %s", err, out)
	}
	contents, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	var actual struct {
		EngineID       uint   `json:"engine_id"`
		SourceEngineID uint   `json:"source_engine_id"`
		Role           string `json:"provision_user"`
		Password       string `json:"provision_password"`
	}
	if err := json.Unmarshal(contents, &actual); err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^addp_gs_delegate_[a-f0-9]{24}$`).MatchString(actual.Role) {
		t.Fatal("installation did not allocate a valid scoped role")
	}
	caller, pass := actual.Role, actual.Password
	defer run("DROP ROLE " + caller)
	defer run("DROP OWNED BY " + caller)
	defer run("DROP SCHEMA " + caller + " CASCADE")
	info, err := os.Stat(output)
	if err != nil || info.Mode().Perm() != 0600 || actual.EngineID != 43 || actual.SourceEngineID != 2 || len(pass) < 42 {
		t.Fatal("invalid private import file")
	}
	port, _ := strconv.Atoi(u.Port())
	source := models.Engine{ID: uint(time.Now().UnixNano()), EngineType: "postgresql", ConnectionInfo: models.ConnectionInfo{"host": u.Hostname(), "port": port, "database": strings.TrimPrefix(u.Path, "/"), "user": u.User.Username(), "password": password, "sslmode": u.Query().Get("sslmode")}}
	defer dbbridge.ClosePool(source.ID)
	canRead := func(table string) bool {
		t.Helper()
		var allowed bool
		if err := owner.QueryRow(ctx, "SELECT has_table_privilege($1,$2,'SELECT')", reader, schema+"."+table).Scan(&allowed); err != nil {
			t.Fatal(err)
		}
		return allowed
	}
	if canRead("railway") {
		t.Fatal("unexpected initial table access")
	}
	delegate := geo.Connection{ProvisionUser: caller, ProvisionPassword: pass}
	if err := EnsureTableRead(ctx, &source, delegate, schema, "railway", reader); err != nil {
		t.Fatal(err)
	}
	if !canRead("railway") || canRead("station") {
		t.Fatal("incorrect table grant scope")
	}
	if err := EnsureTableRead(ctx, &source, geo.Connection{}, schema, "railway", reader); err != nil {
		t.Fatalf("reuse existing read: %v", err)
	}
	if err := EnsureTableRead(ctx, &source, delegate, schema, "notes", reader); err == nil || canRead("notes") {
		t.Fatal("non-spatial table accepted")
	}
	delegateDSN := *u
	delegateDSN.User = url.UserPassword(caller, pass)
	asCaller, err := pgx.Connect(ctx, delegateDSN.String())
	if err != nil {
		t.Fatal(err)
	}
	defer asCaller.Close(context.Background())
	for _, args := range [][]any{{schema, "station", caller}, {"pg_catalog", "pg_class", reader}, {schema, "notes", reader}} {
		if _, err := asCaller.Exec(ctx, fmt.Sprintf("SELECT %s.ensure_table_read($1,$2,$3)", caller), args...); err == nil {
			t.Fatal("delegation outside scope accepted")
		}
	}
	if _, err := asCaller.Exec(ctx, "SELECT * FROM "+schema+".railway"); err == nil {
		t.Fatal("delegation login can read source data")
	}
	run("GRANT UPDATE ON " + schema + ".station TO " + reader)
	if err := EnsureTableRead(ctx, &source, delegate, schema, "station", reader); err == nil || canRead("station") {
		t.Fatal("writable store login accepted")
	}
	if _, err := asCaller.Exec(ctx, fmt.Sprintf("SELECT %s.ensure_table_read($1,$2,$3)", caller), schema, "station", reader); err == nil || canRead("station") {
		t.Fatal("direct call granted read to writable login")
	}

}
