package api

import (
	"bufio"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/addp/common/client"
	"github.com/google/uuid"
)

func TestCDCSourceConnectReceiver(t *testing.T) {
	classpath := os.Getenv("ADDP_TEST_CDC_CONNECT_CLASSPATH")
	if classpath == "" {
		t.Skip("run make test-transfer-cdc-source-guard for the JVM receiver")
	}
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	keyDir := t.TempDir()
	writeKey := func(name, kind string, der []byte) string {
		t.Helper()
		path := filepath.Join(keyDir, name)
		if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: der}), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	pkcs8, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := loadCDCSourceSigner(writeKey("system.pem", "PRIVATE KEY", pkcs8))
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(public)
	if err != nil {
		t.Fatal(err)
	}
	publicPath := writeKey("connect.pem", "PUBLIC KEY", der)
	binding := client.CDCSourceBinding{TenantID: 2, TaskID: 17, ApplyIdentity: uuid.NewString(), DefinitionHash: "fixture",
		Source: client.CDCCaptureSource{Locator: "addp://engine/7/path/public/a?type=table", CaptureID: 5, Generation: 1, Provider: "postgresql", Database: "fixture", Fingerprint: "fixture",
			Subject: client.CDCCaptureSubject{PrincipalID: 2, MembershipID: 3, DefinitionHash: "fixture"}}}
	digest, err := binding.Digest()
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"expire", "shortened", "clock-skew", "renew"} {
		t.Run(mode, func(t *testing.T) {
			process := exec.CommandContext(t.Context(), "java", "-cp", classpath, "SourceLeaseProbe", publicPath, digest, mode)
			process.Stderr = os.Stderr
			out, err := process.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			in, err := process.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := process.Start(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if process.ProcessState == nil {
					_ = process.Process.Kill()
					_ = process.Wait()
				}
			})
			scanner := bufio.NewScanner(out)
			if !scanner.Scan() {
				t.Fatal("receiver failed to start")
			}
			challenge := scanner.Text()
			id, err := uuid.Parse(challenge)
			if err != nil || id.Version() != 4 {
				t.Fatal("invalid receiver challenge")
			}
			deadline := time.Now().UTC().Add(4 * time.Second)
			if mode == "shortened" {
				deadline = time.Now().UTC().Add(time.Minute - time.Second)
			}
			checkedAt, signedDeadline := time.Now().UTC(), deadline
			if mode == "clock-skew" {
				// Authority is thirty seconds ahead of the receiver. The decision still has
				// just four seconds of life, including delivery time.
				checkedAt, signedDeadline = checkedAt.Add(30*time.Second), signedDeadline.Add(30*time.Second)
				time.Sleep(1200 * time.Millisecond)
			}
			decision, err := signer.sign(binding, challenge, checkedAt, signedDeadline)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = fmt.Fprintln(in, decision); err != nil {
				t.Fatal(err)
			}
			if !scanner.Scan() || scanner.Text() != "connected" {
				t.Fatal("receiver did not open its socket")
			}
			if mode == "shortened" || mode == "renew" {
				if !scanner.Scan() {
					t.Fatal("missing renewal challenge")
				}
				firstDeadline := deadline
				renewedAt := time.Now().UTC()
				deadline = renewedAt.Add(800 * time.Millisecond)
				if mode == "renew" {
					deadline = renewedAt.Add(10 * time.Second)
				}
				checkedAt, signedDeadline = renewedAt, deadline
				assertion, err := signer.sign(binding, scanner.Text(), checkedAt, signedDeadline)
				if err != nil {
					t.Fatal(err)
				}
				if _, err = fmt.Fprintln(in, assertion); err != nil {
					t.Fatal(err)
				}
				if mode == "renew" {
					// Leave the next request unanswered, as during a System outage.
					if !scanner.Scan() || scanner.Text() != "awaiting-renewal" {
						t.Fatal("receiver did not request another renewal")
					}
					time.Sleep(time.Until(firstDeadline))
					if _, err = fmt.Fprintln(in, "check-socket"); err != nil {
						t.Fatal(err)
					}
					if !scanner.Scan() || scanner.Text() != "still-connected" {
						t.Fatal("original connection failed after its initial deadline")
					}
				}
			}
			_ = in.Close()
			t.Logf("checked=%s signed_deadline=%s effective_deadline=%s", checkedAt, signedDeadline, deadline)
			if !scanner.Scan() {
				if err := scanner.Err(); err != nil {
					t.Fatalf("read JVM completion receipt: %v", err)
				}
				t.Fatal("JVM exited without a completion receipt")
			}
			received := time.Now().UTC()
			if scanner.Text() != "passed" {
				t.Fatal("unexpected JVM completion receipt")
			}
			if received.After(deadline) {
				t.Fatalf("JVM completion receipt at %s missed effective deadline by %s", received, received.Sub(deadline))
			}
			t.Logf("JVM completion receipt at %s, %s before effective deadline", received, deadline.Sub(received))
			if err := process.Wait(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
