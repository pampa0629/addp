// Package trino owns the coordinator callback for Develop's read-only queries.
package trino

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
)

// Resource mirrors Trino 484's OPA wire format. Catalog names belong to the
// coordinator. A query owner resolves them against its frozen engine bindings.
type Resource struct {
	Catalog struct {
		Name string `json:"name"`
	} `json:"catalog"`
	Table struct {
		Catalog string   `json:"catalogName"`
		Schema  string   `json:"schemaName"`
		Name    string   `json:"tableName"`
		Columns []string `json:"columns"`
	} `json:"table"`
}

type decision func(operation, queryID string, resource Resource) bool

type phase struct {
	ctx         context.Context
	certificate [sha256.Size]byte
	deployment  string
	decide      decision
}

// Callbacks holds only in-flight statements, each with its own capability.
// Preparation and execution register separate capabilities and query IDs.
type Callbacks struct {
	mu     sync.RWMutex
	phases map[string]*phase
}

func (c *Callbacks) register(ctx context.Context, certificate [sha256.Size]byte, deployment string, decide decision) (string, func()) {
	key := rand.Text()
	c.mu.Lock()
	if c.phases == nil {
		c.phases = make(map[string]*phase)
	}
	c.phases[key] = &phase{ctx, certificate, deployment, decide}
	c.mu.Unlock()
	return key, func() { c.mu.Lock(); delete(c.phases, key); c.mu.Unlock() }
}

func (c *Callbacks) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	deployment, ok := strings.CutPrefix(r.URL.Path, "/v1/trino/allow/")
	if !ok || len(deployment) != sha256.Size*2 || r.URL.RawPath != "" || r.URL.RawQuery != "" || r.URL.ForceQuery {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if r.TLS == nil || len(r.TLS.VerifiedChains) == 0 {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	var req struct {
		Input struct {
			Context struct {
				Identity struct {
					Extra map[string]string `json:"extraCredentials"`
				} `json:"identity"`
				QueryID string `json:"queryId"`
			} `json:"context"`
			Action struct {
				Operation string   `json:"operation"`
				Resource  Resource `json:"resource"`
			} `json:"action"`
		} `json:"input"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	if decoder.Decode(&req) != nil || decoder.Decode(new(any)) != io.EOF {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	p := c.phases[req.Input.Context.Identity.Extra["addp_phase"]]
	allowed := p != nil && p.deployment == deployment && p.ctx.Err() == nil && sha256.Sum256(r.TLS.VerifiedChains[0][0].Raw) == p.certificate && p.decide(req.Input.Action.Operation, req.Input.Context.QueryID, req.Input.Action.Resource)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(struct {
		Result bool `json:"result"`
	}{allowed})
}
