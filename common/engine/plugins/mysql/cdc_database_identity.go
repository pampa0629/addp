package mysql

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/addp/common/engine/plugin"
	mysql "github.com/go-sql-driver/mysql"
)

// OpenCDCIdentity opens a purpose-specific account from the calling service's
// private directory. The engine's runtime password is never used.
func OpenCDCIdentity(directory string, tenant, engine uint, version int64, database string, connection plugin.ConnectionInfo) (*sql.DB, error) {
	if directory == "" {
		return nil, errors.New("MySQL CDC database is not configured")
	}
	key := fmt.Sprintf("%d-%d-%d.json", tenant, engine, version)
	contents, err := os.ReadFile(filepath.Join(directory, key))
	if err != nil {
		return nil, errors.New("MySQL CDC database identity is unavailable")
	}
	var secret struct {
		User     string
		Password string
		TLS      bool
	}
	decoder := json.NewDecoder(bytes.NewReader(contents))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&secret); err != nil || !json.Valid(contents) || secret.User == "" || secret.Password == "" {
		return nil, errors.New("invalid MySQL CDC database identity")
	}
	endpoint := plugin.ParseDriverConnInfo(connection, 3306, "")
	if endpoint.Host == "" || secret.User == endpoint.User {
		return nil, errors.New("MySQL CDC operation requires an independent account on the approved engine")
	}
	cfg := mysql.NewConfig()
	cfg.Net, cfg.Addr = "tcp", net.JoinHostPort(endpoint.Host, strconv.Itoa(endpoint.Port))
	cfg.User, cfg.Passwd, cfg.DBName = secret.User, secret.Password, database
	cfg.ParseTime, cfg.Timeout = true, 10*time.Second
	if secret.TLS {
		cfg.TLSConfig = "true"
	}
	connector, err := mysql.NewConnector(cfg)
	if err != nil {
		return nil, err
	}
	return sql.OpenDB(connector), nil
}
