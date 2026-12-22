package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"os"
	"time"

	"github.com/Tencent/WeKnora/internal/addpsource"
	"github.com/Tencent/WeKnora/internal/infrastructure/docparser"
)

// One local job on a private socket. No paths, storage clients or user tokens.
// The caller retains all storage credentials and makes each access decision.
type requestSource struct {
	send    *json.Encoder
	receive *json.Decoder
}

func (s requestSource) Check(_ context.Context) error {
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

func (s requestSource) Read(_ context.Context) ([]byte, error) {
	if err := s.send.Encode("read"); err != nil {
		return nil, err
	}
	var data []byte
	err := s.receive.Decode(&data)
	return data, err
}

func main() {
	if run() != nil {
		os.Exit(1)
	}
}

func run() error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	conn, err := net.DialTimeout("unix", os.Getenv("ADDP_SOURCE_SOCKET"), 5*time.Second)
	if err != nil {
		return err
	}
	defer conn.Close()
	if err = conn.SetDeadline(time.Now().Add(time.Minute)); err != nil {
		return err
	}
	src := requestSource{json.NewEncoder(conn), json.NewDecoder(conn)}
	var expected string
	if err = src.receive.Decode(&expected); err != nil {
		return err
	}
	digest, err := hex.DecodeString(expected)
	if err != nil || len(digest) != 32 {
		return errors.New("invalid digest")
	}
	reader, err := docparser.NewGRPCDocumentReader(os.Getenv("ADDP_DOCREADER_ADDRESS"))
	if err != nil {
		return err
	}
	defer reader.Close()
	chunks, err := addpsource.Parse(ctx, src, [32]byte(digest), "pdf", reader)
	if err != nil {
		// Do not forward parser messages, filenames or document bytes to the caller.
		_ = src.send.Encode("rejected")
		return err
	}
	return src.send.Encode(chunks)
}
