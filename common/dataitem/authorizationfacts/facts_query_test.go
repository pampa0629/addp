package authorizationfacts

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestAuthorizationFactsBatchBindsEveryRequestedIdentity(t *testing.T) {
	facts := authorizationTestFacts(t)
	missing := strings.Repeat("b", 64)
	query := AuthorizationFactsQuery{Fingerprints: []string{facts.ItemFingerprint, missing}}
	batch := AuthorizationFactsBatch{Data: []AuthorizationFactsResult{{ItemFingerprint: facts.ItemFingerprint, Facts: &facts}, {ItemFingerprint: missing}}}
	raw, _ := json.Marshal(batch)
	var decoded AuthorizationFactsBatch
	if json.Unmarshal(raw, &decoded) != nil || decoded.Validate(query) != nil {
		t.Fatal("exact ordered batch rejected")
	}
	for _, body := range []string{
		strings.Replace(string(raw), `"data":`, `"data":[],"data":`, 1),
		strings.Replace(string(raw), `"facts":null`, `"facts":null,"facts":null`, 1),
		strings.Replace(string(raw), `"facts":null`, `"private":"x"`, 1),
		`{"data":null}`, string(raw) + `{}`,
	} {
		if json.Unmarshal([]byte(body), &decoded) == nil {
			t.Fatal("malformed batch accepted")
		}
	}
	batch.Data[0], batch.Data[1] = batch.Data[1], batch.Data[0]
	if batch.Validate(query) == nil {
		t.Fatal("reordered results accepted")
	}
	batch.Data = batch.Data[:1]
	if batch.Validate(query) == nil {
		t.Fatal("partial batch accepted")
	}
	bounded := AuthorizationFactsQuery{}
	for i := 0; i < MaxAuthorizationFactsQueryItems; i++ {
		bounded.Fingerprints = append(bounded.Fingerprints, fmt.Sprintf("%064x", i+1))
	}
	requestBody, err := json.Marshal(bounded)
	if err != nil || bounded.Validate() != nil || len(requestBody) > MaxAuthorizationFactsQueryBytes {
		t.Fatalf("full exact batch exceeds the request budget: bytes=%d err=%v", len(requestBody), err)
	}
	bounded.Fingerprints = append(bounded.Fingerprints, fmt.Sprintf("%064x", MaxAuthorizationFactsQueryItems+1))
	if bounded.Validate() == nil {
		t.Fatal("owner accepted a batch above the item limit")
	}
	for _, fps := range [][]string{nil, {missing, missing}, {"invalid"}} {
		if (AuthorizationFactsQuery{Fingerprints: fps}).Validate() == nil {
			t.Fatal("invalid query accepted")
		}
	}
}

func TestAuthorizationFactsEnvelopeStrictFields(t *testing.T) {
	f := authorizationTestFacts(t)
	fact, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	fp := fmt.Sprintf("%q", f.ItemFingerprint)
	row := `{"facts":` + string(fact) + `,"item_fingerprint":` + fp + `}`
	valid := `{"data":[` + row + `]}`
	var batch AuthorizationFactsBatch
	if err := json.Unmarshal([]byte(valid), &batch); err != nil || batch.Validate(AuthorizationFactsQuery{Fingerprints: []string{f.ItemFingerprint}}) != nil {
		t.Fatal("valid reversed fields rejected", err)
	}
	for name, body := range map[string]string{
		"case alias":            strings.Replace(valid, `"data"`, `"Data"`, 1),
		"escaped duplicate":     strings.Replace(valid, `"facts":`, `"fa\u0063ts":null,"facts":`, 1),
		"unknown batch field":   strings.Replace(valid, `"data":`, `"extra":null,"data":`, 1),
		"missing explicit null": `{"data":[{"item_fingerprint":` + fp + `}]}`,
		"missing identity":      `{"data":[{"facts":null}]}`,
		"duplicate nested key":  strings.Replace(valid, `"layout":`, `"layout":"single","layout":`, 1),
		"unknown nested key":    strings.Replace(valid, `"layout":`, `"unknown":null,"layout":`, 1),
		"oversize row":          `{"data":[{"item_fingerprint":` + fp + `,"facts":` + strings.Repeat(" ", MaxAuthorizationFactsBytes+256) + `null}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			if json.Unmarshal([]byte(body), &batch) == nil {
				t.Fatal("malformed batch accepted")
			}
			if len(batch.Data) != 1 || batch.Data[0].Facts == nil || batch.Data[0].ItemFingerprint != f.ItemFingerprint {
				t.Fatal("failed decode changed previous batch")
			}
		})
	}
}
