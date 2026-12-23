package trino

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strconv"
	"strings"
)

// Source binds a frozen System registration to the deployment's JDBC connection.
type Source struct {
	Replica                 *DorisReplica `json:"replica,omitempty"`
	Catalog                 string        `json:"catalog"`
	EngineID                uint          `json:"engine_id"`
	Version                 int64         `json:"version"`
	EngineType              string        `json:"engine_type"`
	Host                    string        `json:"host"`
	Port                    uint16        `json:"port"`
	Database                string        `json:"database"`
	User                    string        `json:"user"`
	JDBCHost                string        `json:"jdbc_host"`
	JDBCUser                string        `json:"jdbc_user"`
	JDBCPort                uint16        `json:"jdbc_port,omitempty"`
	ServerUUID              string        `json:"server_uuid,omitempty"`
	ServerCertificateSHA256 string        `json:"server_certificate_sha256,omitempty"`
}

// DorisReplica is physical routing evidence. The original engine owns the data path.
type DorisReplica struct {
	EngineID   uint   `json:"engine_id"`
	Version    int64  `json:"version"`
	Host       string `json:"host"`
	Port       uint16 `json:"port"`
	User       string `json:"user"`
	FE         string `json:"fe"`
	ClusterID  int64  `json:"cluster_id"`
	Table      string `json:"table"`
	Partitions string `json:"partitions"`
	Sealed     bool   `json:"sealed"`
}

func (s Source) clone() Source {
	if s.Replica != nil {
		r := *s.Replica
		s.Replica = &r
	}
	return s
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
		physicalHost := s.Host
		if r := s.Replica; r != nil {
			if ids[r.EngineID] || !s.validReplica() {
				return nil, errors.New("invalid sealed Doris deployment")
			}
			ids[r.EngineID] = true
			physicalHost = r.Host
		}
		if s.EngineID == 0 || s.Version <= 0 || ids[s.EngineID] || s.Catalog == "" || d.sources[s.Catalog].EngineID != 0 ||
			!s.validConnector() || s.Host == "" || s.Port == 0 || s.Database == "" ||
			s.User == "" || s.JDBCUser == "" || strings.Contains(s.JDBCUser, "${") || !validJDBCHost(physicalHost, s.JDBCHost) {
			return nil, errors.New("invalid Trino catalog binding")
		}
		ids[s.EngineID] = true
		d.sources[s.Catalog] = s
	}
	return d, nil
}

var serverUUID = regexp.MustCompile(`^[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}$`)

var (
	dorisName = regexp.MustCompile(`^[a-z_][a-z0-9_]*$`)
	dorisUser = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z_0-9]*$`)
	dorisFE   = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)
	dorisHost = regexp.MustCompile(`^[a-zA-Z0-9.-]+$`)
)

func (s Source) validReplica() bool {
	r := s.Replica
	if s.EngineType != "doris" || !r.Sealed || r.EngineID == 0 || r.Version <= 0 || !dorisHost.MatchString(r.Host) || r.Port == 0 ||
		(r.Port == s.Port && (validJDBCHost(r.Host, s.Host) || validJDBCHost(s.Host, r.Host))) ||
		r.User != s.JDBCUser || !dorisUser.MatchString(r.User) || strings.EqualFold(r.User, "root") || strings.EqualFold(r.User, "admin") ||
		!dorisFE.MatchString(r.FE) || r.ClusterID <= 0 || !dorisName.MatchString(s.Database) || !dorisName.MatchString(r.Table) || len(r.Partitions) > 8192 {
		return false
	}
	var last int64
	for _, part := range strings.Split(r.Partitions, ",") {
		id, version, _ := strings.Cut(part, ":")
		n, e := strconv.ParseInt(id, 10, 64)
		v, err := strconv.ParseInt(version, 10, 64)
		if e != nil || err != nil || n <= last || v <= 0 || strconv.FormatInt(n, 10) != id || strconv.FormatInt(v, 10) != version {
			return false
		}
		last = n
	}
	return true
}

func (s Source) validConnector() bool {
	if (s.EngineType == "doris") != (s.Replica != nil) {
		return false
	}
	switch s.EngineType {
	case "mysql", "postgresql":
		return s.JDBCPort == 0 && s.ServerUUID == "" && s.ServerCertificateSHA256 == ""
	case "starrocks", "doris":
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
	return s.clone(), ok && (s.Replica == nil || s.Replica.Table == table.Name) && (s.EngineType == "postgresql" || s.Database == table.Schema)
}
