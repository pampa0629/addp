package addpsource

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"os"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/infrastructure/docparser"
)

// The private test socket carries only the sample bytes and derived chunks.
// The caller retains all storage credentials and makes each access decision.
type pilotSource struct {
	send    *json.Encoder
	receive *json.Decoder
}

func (s pilotSource) Check(_ context.Context) error {
	if err := s.send.Encode("check"); err != nil {
		return err
	}
	var allowed bool
	if err := s.receive.Decode(&allowed); err != nil {
		return err
	}
	if !allowed {
		return errors.New("source unavailable")
	}
	return nil
}

func (s pilotSource) Read(_ context.Context) ([]byte, error) {
	if err := s.send.Encode("read"); err != nil {
		return nil, err
	}
	var data []byte
	err := s.receive.Decode(&data)
	return data, err
}

func TestPilotPDF(t *testing.T) {
	path := os.Getenv("ADDP_PILOT_SOCKET")
	if path == "" {
		t.Skip("requires isolated Knowledge pilot")
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	conn, err := net.DialTimeout("unix", path, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err = conn.SetDeadline(time.Now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	src := pilotSource{json.NewEncoder(conn), json.NewDecoder(conn)}
	var expected string
	if err := src.receive.Decode(&expected); err != nil {
		t.Fatal(err)
	}
	digest, err := hex.DecodeString(expected)
	if err != nil || len(digest) != 32 {
		t.Fatal("invalid sample digest")
	}
	reader, err := docparser.NewGRPCDocumentReader("127.0.0.1:" + os.Getenv("ADDP_TEST_READER_PORT"))
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	chunks, err := Parse(ctx, src, [32]byte(digest), "pdf", reader)
	if err != nil {
		t.Fatal(err)
	}
	if err = src.send.Encode(chunks); err != nil {
		t.Fatal(err)
	}
}
