package trino

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strings"
)

// Source binds a frozen System registration to the deployment's JDBC connection.
type Source struct {
	Catalog                 string `json:"catalog"`
	EngineID                uint   `json:"engine_id"`
	Version                 int64  `json:"version"`
	EngineType              string `json:"engine_type"`
	Host                    string `json:"host"`
	Port                    uint16 `json:"port"`
	Database                string `json:"database"`
	User                    string `json:"user"`
	JDBCHost                string `json:"jdbc_host"`
	JDBCUser                string `json:"jdbc_user"`
	JDBCPort                uint16 `json:"jdbc_port,omitempty"`
	ServerUUID              string `json:"server_uuid,omitempty"`
	ServerCertificateSHA256 string `json:"server_certificate_sha256,omitempty"`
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
			!s.validConnector() || s.Host == "" || s.Port == 0 || s.Database == "" ||
			s.User == "" || s.JDBCUser == "" || strings.Contains(s.JDBCUser, "${") || !validJDBCHost(s.Host, s.JDBCHost) {
			return nil, errors.New("invalid Trino catalog binding")
		}
		ids[s.EngineID] = true
		d.sources[s.Catalog] = s
	}
	return d, nil
}

var serverUUID = regexp.MustCompile(`^[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}$`)

func (s Source) validConnector() bool {
	switch s.EngineType {
	case "mysql", "postgresql":
		return s.JDBCPort == 0 && s.ServerUUID == "" && s.ServerCertificateSHA256 == ""
	case "starrocks":
		return s.JDBCPort == 0 && s.ServerUUID == "" && len(s.ServerCertificateSHA256) == 64 && isHex(s.ServerCertificateSHA256)
	case "clickhouse":
		return s.JDBCPort != 0 && s.JDBCPort != s.Port && serverUUID.MatchString(s.ServerUUID) && s.ServerUUID != "00000000-0000-0000-0000-000000000000"
	default:
		return false
	}
}

func isHex(value string) bool {
	for _, r := range value {
		if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F')) {
			return false
		}
	}
	return true
}

func validJDBCHost(registered, jdbc string) bool {
	return strings.EqualFold(registered, jdbc) || (strings.EqualFold(jdbc, "host.docker.internal") &&
		(strings.EqualFold(registered, "localhost") || registered == "127.0.0.1"))
}

func (d *Deployment) Source(table Table) (Source, bool) {
	s, ok := d.sources[table.Catalog]
	return s, ok && (s.EngineType == "postgresql" || s.Database == table.Schema)
}
