package trino

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCoordinatorCertificateAndStatementBinding(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	rootKeyPub, rootKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	root := &x509.Certificate{SerialNumber: big.NewInt(1), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour)}
	rootDER, err := x509.CreateCertificate(rand.Reader, root, root, rootKeyPub, rootKey)
	if err != nil {
		t.Fatal(err)
	}
	write := func(name string, b []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("client-ca.crt", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: rootDER}))
	pool := x509.NewCertPool()
	pool.AddCert(rootFromDER(t, rootDER))
	issue := func(serial int64, usage x509.ExtKeyUsage) tls.Certificate {
		t.Helper()
		pub, key, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		leaf := &x509.Certificate{SerialNumber: big.NewInt(serial), IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, NotBefore: root.NotBefore, NotAfter: root.NotAfter, ExtKeyUsage: []x509.ExtKeyUsage{usage}, KeyUsage: x509.KeyUsageDigitalSignature}
		der, err := x509.CreateCertificate(rand.Reader, leaf, root, pub, rootKey)
		if err != nil {
			t.Fatal(err)
		}
		if usage == x509.ExtKeyUsageServerAuth {
			k, err := x509.MarshalPKCS8PrivateKey(key)
			if err != nil {
				t.Fatal(err)
			}
			write("server.crt", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
			write("server.key", pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: k}))
		}
		return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
	}
	issue(2, x509.ExtKeyUsageServerAuth)
	coordinator, other := issue(3, x509.ExtKeyUsageClientAuth), issue(4, x509.ExtKeyUsageClientAuth)
	makeClient := func(cert ...tls.Certificate) *http.Client {
		tr := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, Certificates: cert, MinVersion: tls.VersionTLS12}}
		t.Cleanup(tr.CloseIdleConnections)
		return &http.Client{Transport: tr, Timeout: 3 * time.Second}
	}
	client, otherClient := makeClient(coordinator), makeClient(other)
	cb := &Callbacks{}
	temp, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := temp.Addr().String()
	temp.Close()
	srv, l, err := cb.Listen(addr, dir)
	if err != nil {
		t.Fatal(err)
	}
	go srv.Serve(l)
	t.Cleanup(func() { srv.Close() })
	deployment := testDeployment(t)
	url := "https://" + addr + "/v1/trino/allow/" + deployment.digest
	if resp, err := makeClient().Get(url); err == nil {
		resp.Body.Close()
		t.Fatal("missing client certificate accepted")
	}
	send := func(client *http.Client, key, op, id, resource string) bool {
		t.Helper()
		body := fmt.Sprintf(`{"input":{"context":{"identity":{"user":"any","extraCredentials":{"addp_phase":%q}},"queryId":%q},"action":{"operation":%q,"resource":%s}}}`, key, id, op, resource)
		resp, err := client.Post(url, "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var verdict struct{ Result bool }
		if err := json.NewDecoder(resp.Body).Decode(&verdict); err != nil || resp.StatusCode != 200 {
			t.Fatalf("callback HTTP %d %v", resp.StatusCode, err)
		}
		return verdict.Result
	}
	source := `{"table":{"catalogName":"pg","schemaName":"public","tableName":"orders","columns":["id"]}}`
	pin := sha256.Sum256(coordinator.Certificate[0])
	var previous string
	validate := func(key string) (string, error) {
		previous = key
		oldURL := url
		otherDeployment, err := ReadDeployment([]byte(`[{"catalog":"pg","engine_id":1,"version":3,"engine_type":"postgresql","host":"pg-twin","port":5432,"database":"test","user":"reader","jdbc_host":"pg-twin","jdbc_user":"trino_reader"}]`))
		if err != nil {
			t.Fatal(err)
		}
		url = strings.Replace(url, deployment.digest, otherDeployment.digest, 1)
		if send(client, key, "ExecuteQuery", "", "{}") {
			t.Fatal("changed deployment admitted")
		}
		url = oldURL
		if send(otherClient, key, "SelectFromColumns", "v", source) || !send(client, key, "ExecuteQuery", "", "{}") || !send(client, key, "AccessCatalog", "v", `{"catalog":{"name":"pg"}}`) || !send(client, key, "SelectFromColumns", "v", source) {
			t.Fatal("prepare callback boundary")
		}
		return "v", nil
	}
	reads, err := cb.statement(t.Context(), pin, deployment, []string{"pg"}, nil, validate)
	if err != nil {
		t.Fatal(err)
	}
	if send(client, previous, "SelectFromColumns", "v", source) {
		t.Fatal("expired preparation capability accepted")
	}
	_, err = cb.statement(t.Context(), pin, deployment, []string{"pg"}, reads, func(k string) (string, error) {
		if !send(client, k, "SelectFromColumns", "e", source) {
			t.Fatal("matching execution rejected")
		}
		return "e", nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ op, id, resource string }{
		{"SelectFromColumns", "e", strings.Replace(source, `"id"`, `"secret"`, 1)},
		{"SelectFromColumns", "e", strings.Replace(source, "orders", "different", 1)},
		{"AccessCatalog", "e", `{"catalog":{"name":"unregistered"}}`},
		{"ExecuteFunction", "e", "{}"},
		{"SelectFromColumns", "other-query", source},
	} {
		_, err := cb.statement(t.Context(), pin, deployment, []string{"pg"}, reads, func(k string) (string, error) {
			if !send(client, k, "SelectFromColumns", "e", source) || send(client, k, tc.op, tc.id, tc.resource) {
				t.Fatalf("unexpected policy decision for %+v", tc)
			}
			return "e", nil
		})
		if err == nil {
			t.Fatal("denied execution evidence admitted")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	_, err = cb.statement(ctx, pin, deployment, []string{"pg"}, reads, func(k string) (string, error) {
		cancel()
		if send(client, k, "SelectFromColumns", "e", source) {
			t.Fatal("cancelled phase admitted")
		}
		return "e", nil
	})
	if err == nil {
		t.Fatal("cancelled statement accepted")
	}
}
func rootFromDER(t *testing.T, b []byte) *x509.Certificate {
	t.Helper()
	c, err := x509.ParseCertificate(b)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func testDeployment(t *testing.T) *Deployment {
	t.Helper()
	d, err := ReadDeployment([]byte(`[{"catalog":"pg","engine_id":1,"version":2,"engine_type":"postgresql","host":"pg","port":5432,"database":"test","user":"reader","jdbc_host":"pg","jdbc_user":"trino_reader"}]`))
	if err != nil {
		t.Fatal(err)
	}
	return d
}
