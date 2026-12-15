package trino

import (
	"bytes"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
)

// OpenCoordinator resolves a System registration against operator-owned files.
// Neither the engine registration nor the SQL caller supplies a CA, pin or manifest.
func (c *Callbacks) OpenCoordinator(directory string, tenantID, engineID uint, connectionVersion int64, endpoint string) (*Coordinator, error) {
	if !filepath.IsAbs(directory) || tenantID == 0 || engineID == 0 || connectionVersion <= 0 {
		return nil, errors.New("unapproved Trino coordinator")
	}
	dir := filepath.Join(directory, "coordinators", strconv.FormatUint(uint64(tenantID), 10), strconv.FormatUint(uint64(engineID), 10), strconv.FormatInt(connectionVersion, 10))
	data, err := os.ReadFile(filepath.Join(dir, "coordinator.json"))
	if err != nil {
		return nil, errors.New("unapproved Trino coordinator")
	}
	var approval struct {
		Endpoint string `json:"endpoint"`
		Pin      string `json:"certificate_sha256"`
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&approval) != nil || decoder.Decode(new(any)) != io.EOF || approval.Endpoint != endpoint {
		return nil, errors.New("unapproved Trino coordinator endpoint")
	}
	pin, err := hex.DecodeString(approval.Pin)
	if err != nil || len(pin) != sha256.Size {
		return nil, errors.New("invalid Trino coordinator certificate fingerprint")
	}
	raw, err := os.ReadFile(filepath.Join(dir, "sources.json"))
	if err != nil {
		return nil, errors.New("missing approved Trino source deployment")
	}
	deployment, err := ReadDeployment(raw)
	if err != nil {
		return nil, err
	}
	ca, err := os.ReadFile(filepath.Join(directory, "client-ca.crt"))
	roots := x509.NewCertPool()
	if err != nil || !roots.AppendCertsFromPEM(ca) {
		return nil, errors.New("invalid Trino coordinator CA")
	}
	return newCoordinator(approval.Endpoint, &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}, c, [sha256.Size]byte(pin), deployment)
}
