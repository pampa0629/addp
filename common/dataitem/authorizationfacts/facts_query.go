package authorizationfacts

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"unicode/utf8"
)

const MaxAuthorizationFactsQueryItems = 64
const MaxAuthorizationFactsQueryBytes = 8 << 10
const MaxAuthorizationFactsBatchBytes = MaxAuthorizationFactsQueryItems*(MaxAuthorizationFactsBytes+256) + 256

// AuthorizationFactsQuery is an exact, bounded owner read, never a permission.
type AuthorizationFactsQuery struct {
	Fingerprints []string `json:"fingerprints"`
}

func (q AuthorizationFactsQuery) Validate() error {
	if len(q.Fingerprints) == 0 || len(q.Fingerprints) > MaxAuthorizationFactsQueryItems {
		return errors.New("invalid authorization facts query size")
	}
	seen := map[string]bool{}
	for _, fp := range q.Fingerprints {
		if !ValidItemFingerprint(fp) || seen[fp] {
			return errors.New("invalid authorization facts query identity")
		}
		seen[fp] = true
	}
	return nil
}

// Facts is explicitly null for an absent/deleted item in the current tenant.
// A failed dependency is an error for the whole query, never a null entry.
type AuthorizationFactsResult struct {
	ItemFingerprint string              `json:"item_fingerprint"`
	Facts           *AuthorizationFacts `json:"facts"`
}

type AuthorizationFactsBatch struct {
	Data []AuthorizationFactsResult `json:"data"`
}

func (b *AuthorizationFactsBatch) Validate(q AuthorizationFactsQuery) error {
	if b == nil || q.Validate() != nil || len(b.Data) != len(q.Fingerprints) {
		return errors.New("incomplete authorization facts batch")
	}
	for i, result := range b.Data {
		if result.ItemFingerprint != q.Fingerprints[i] || result.Facts != nil && (result.Facts.ItemFingerprint != result.ItemFingerprint || result.Facts.Validate() != nil) {
			return errors.New("unbound authorization facts result")
		}
		if result.Facts != nil {
			encoded, err := json.Marshal(result.Facts)
			if err != nil || len(encoded) > MaxAuthorizationFactsBytes {
				return errors.New("authorization fact exceeds wire budget")
			}
		}
	}
	return nil
}

// Decode only the envelope here. Each result and each non-null fact has its
// own strict UnmarshalJSON, including the tighter depth limit on facts.
func decodeFactsObject(raw []byte, maxBytes int, fields map[string]any) error {
	if len(raw) > maxBytes || !utf8.Valid(raw) {
		return errors.New("invalid authorization facts envelope size")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	if token, err := d.Token(); err != nil || token != json.Delim('{') {
		return errors.New("invalid authorization facts envelope")
	}
	for d.More() {
		token, err := d.Token()
		key, ok := token.(string)
		if err != nil || !ok || fields[key] == nil {
			return errors.New("unknown or duplicate authorization facts envelope field")
		}
		if err := d.Decode(fields[key]); err != nil {
			return err
		}
		delete(fields, key)
	}
	if token, err := d.Token(); err != nil || token != json.Delim('}') || len(fields) != 0 {
		return errors.New("incomplete authorization facts envelope")
	}
	if _, err := d.Token(); err != io.EOF {
		return errors.New("trailing authorization facts envelope")
	}
	return nil
}

func (r *AuthorizationFactsResult) UnmarshalJSON(raw []byte) error {
	var value AuthorizationFactsResult
	if err := decodeFactsObject(raw, MaxAuthorizationFactsBytes+256, map[string]any{
		"item_fingerprint": &value.ItemFingerprint, "facts": &value.Facts,
	}); err != nil {
		return err
	}
	if !ValidItemFingerprint(value.ItemFingerprint) {
		return errors.New("invalid authorization facts result identity")
	}
	*r = value
	return nil
}

func (b *AuthorizationFactsBatch) UnmarshalJSON(raw []byte) error {
	var value AuthorizationFactsBatch
	if err := decodeFactsObject(raw, MaxAuthorizationFactsBatchBytes, map[string]any{"data": &value.Data}); err != nil {
		return err
	}
	if len(value.Data) == 0 || len(value.Data) > MaxAuthorizationFactsQueryItems {
		return errors.New("invalid authorization facts result count")
	}
	*b = value
	return nil
}
