package api

import (
	"crypto/ed25519"

	"crypto/x509"
	"encoding/base64"

	"encoding/json"
	"encoding/pem"
	"errors"
	"os"
	"time"

	"github.com/addp/common/client"
)

// This JWS is for the source socket guard only. Platform APIs do not accept it as a credential.
const cdcSourceProtectedHeader = `{"alg":"EdDSA","typ":"addp-cdc-source+jws"}`

type cdcSourceSigner struct {
	key ed25519.PrivateKey
}

func loadCDCSourceSigner(path string) (*cdcSourceSigner, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	block, rest := pem.Decode(raw)
	if block == nil || block.Type != "PRIVATE KEY" || len(rest) != 0 {
		return nil, errors.New("expected one PKCS#8 private key")
	}
	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, errors.New("invalid PKCS#8 key")
	}
	signingKey, ok := key.(ed25519.PrivateKey)
	if !ok {
		return nil, errors.New("CDC signer requires Ed25519")
	}
	return &cdcSourceSigner{key: signingKey}, nil
}

type cdcSourceDecision struct {
	Binding   string    `json:"binding"`
	Challenge string    `json:"challenge"`
	CheckedAt time.Time `json:"checked_at"`
	ExpiresAt time.Time `json:"expires_at"`
}

func (s *cdcSourceSigner) sign(binding client.CDCSourceBinding, challenge string, checkedAt, expiresAt time.Time) (string, error) {
	digest, err := binding.Digest()
	if err != nil {
		return "", err
	}
	body, err := json.Marshal(cdcSourceDecision{digest, challenge, checkedAt.UTC(), expiresAt.UTC()})
	if err != nil {
		return "", err
	}
	encoding := base64.RawURLEncoding
	input := encoding.EncodeToString([]byte(cdcSourceProtectedHeader)) + "." + encoding.EncodeToString(body)
	signature := ed25519.Sign(s.key, []byte(input))
	return input + "." + encoding.EncodeToString(signature), nil
}
