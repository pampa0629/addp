package runtimelog

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"strings"
)

// The launcher and receiver share a one-shot pipe, never a file or an
// environment variable. Only matching metadata crosses the process boundary.
type receiverRules struct {
	Salt    [16]byte
	Entries map[byte][]receiverEntry
}

type receiverEntry struct {
	Size   int
	Digest [sha256.Size]byte
}

// Use a coarse filter on the minimum protected length. Verify the entire
// candidate before redacting, including embedded and non-ASCII values.
const minSecretBytes = 6

func (r *receiverRules) bucket(value string) byte {
	var prefix [16 + minSecretBytes]byte
	copy(prefix[:], r.Salt[:])
	copy(prefix[16:], value)
	return sha256.Sum256(prefix[:])[0]
}

func (r *receiverRules) digest(value string) [sha256.Size]byte {
	h := sha256.New()
	h.Write(r.Salt[:])
	h.Write([]byte(value))
	var out [sha256.Size]byte
	h.Sum(out[:0])
	return out
}

// WriteReceiverRules snapshots the launch environment without sending its values.
func WriteReceiverRules(w io.Writer) error {
	rules := receiverRules{Entries: make(map[byte][]receiverEntry)}
	if _, err := rand.Read(rules.Salt[:]); err != nil {
		return err
	}
	for _, value := range environmentSecrets() {
		if len(value) <= MaxEventBytes {
			bucket := rules.bucket(value)
			rules.Entries[bucket] = append(rules.Entries[bucket], receiverEntry{len(value), rules.digest(value)})
		}
	}
	return json.NewEncoder(w).Encode(rules)
}

// LoadReceiverRules must succeed before either business stream is consumed.
func (o *Options) LoadReceiverRules(r io.Reader) error {
	var rules receiverRules
	if err := json.NewDecoder(r).Decode(&rules); err != nil || rules.Entries == nil || rules.Salt == [16]byte{} {
		return errors.New("invalid runtime log receiver rules")
	}
	for _, group := range rules.Entries {
		for _, rule := range group {
			if rule.Size < minSecretBytes || rule.Size > MaxEventBytes || rule.Digest == [sha256.Size]byte{} {
				return errors.New("invalid runtime log receiver rule")
			}
		}
	}
	o.receiverRules = &rules
	return nil
}

func (r *receiverRules) mask(value string) string {
	if r == nil || len(r.Entries) == 0 {
		return value
	}
	var out strings.Builder
	start := 0
	for i := 0; i+minSecretBytes <= len(value); i++ {
		bucket := r.bucket(value[i:])
		longest := 0
		for _, rule := range r.Entries[bucket] {
			if rule.Size > longest && rule.Size <= len(value)-i && r.digest(value[i:i+rule.Size]) == rule.Digest {
				longest = rule.Size
			}
		}
		if longest > 0 {
			out.WriteString(value[start:i])
			out.WriteString("[REDACTED]")
			start = i + longest
			i = start - 1
		}
	}
	if start == 0 {
		return value
	}
	out.WriteString(value[start:])
	return out.String()
}
