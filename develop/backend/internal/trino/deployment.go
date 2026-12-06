package trino

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"strings"
)

// Source binds a frozen System registration to the deployment's JDBC connection.
type Source struct {
	Catalog    string `json:"catalog"`
	EngineID   uint   `json:"engine_id"`
	Version    int64  `json:"version"`
	EngineType string `json:"engine_type"`
	Host       string `json:"host"`
	Port       uint16 `json:"port"`
	Database   string `json:"database"`
	User       string `json:"user"`
	JDBCHost   string `json:"jdbc_host"`
	JDBCUser   string `json:"jdbc_user"`
}

type Deployment struct {
	digest  string
	sources map[string]Source
}

func ReadDeployment(data []byte) (*Deployment, error) {
	var sources []Source
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&sources) != nil || decoder.Decode(new(any)) != io.EOF || len(sources) == 0 {
		return nil, errors.New("invalid Trino source deployment")
	}
	hash := sha256.Sum256(data)
	d := &Deployment{hex.EncodeToString(hash[:]), make(map[string]Source, len(sources))}
	ids := make(map[uint]bool, len(sources))
	for _, s := range sources {
		if s.EngineID == 0 || s.Version <= 0 || ids[s.EngineID] || s.Catalog == "" || d.sources[s.Catalog].EngineID != 0 ||
			(s.EngineType != "mysql" && s.EngineType != "postgresql") || s.Host == "" || s.Port == 0 || s.Database == "" ||
			s.User == "" || s.JDBCUser == "" || strings.Contains(s.JDBCUser, "${") || !validJDBCHost(s.Host, s.JDBCHost) {
			return nil, errors.New("invalid Trino catalog binding")
		}
		ids[s.EngineID] = true
		d.sources[s.Catalog] = s
	}
	return d, nil
}

func validJDBCHost(registered, jdbc string) bool {
	return strings.EqualFold(registered, jdbc) || (strings.EqualFold(jdbc, "host.docker.internal") &&
		(strings.EqualFold(registered, "localhost") || registered == "127.0.0.1"))
}

func (d *Deployment) Source(table Table) (Source, bool) {
	s, ok := d.sources[table.Catalog]
	return s, ok && (s.EngineType != "mysql" || s.Database == table.Schema)
}
