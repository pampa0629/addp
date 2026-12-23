package trino

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

// ErrNoAvailableWorker indicates the coordinator observed zero active workers.
var ErrNoAvailableWorker = errors.New("no available Trino worker")

// SourceError is a closed diagnostic from the pinned coordinator and JDBC overlay.
type SourceError string

func (e SourceError) Error() string { return string(e) }

const (
	SourceReadDenied          SourceError = "trino_source_read_denied"
	SourceConnectionFailed    SourceError = "trino_source_connection_failed"
	SourceRelationUnsupported SourceError = "trino_source_relation_unsupported"
	TypeMismatch              SourceError = "type_mismatch"
)

// ErrSourceTableUnavailable indicates that native preparation could not resolve a table.
var ErrSourceTableUnavailable = errors.New("Trino source table is unavailable")

// Coordinator submits one phase credential only to the TLS endpoint of its registered cluster.
type Coordinator struct {
	endpoint   *url.URL
	client     *http.Client
	callback   *Callbacks
	pin        [sha256.Size]byte
	deployment *Deployment
	// OnStatement is installed before the coordinator is used. It observes
	// a completed protocol exchange, never SQL, page contents or errors.
	OnStatement func(context.Context, StatementTiming)
}

func newCoordinator(endpoint string, config *tls.Config, callback *Callbacks, pin [sha256.Size]byte, deployment *Deployment) (*Coordinator, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Path != "" && u.Path != "/" ||
		u.RawQuery != "" || u.Fragment != "" || deployment == nil || config == nil || config.InsecureSkipVerify || callback == nil || pin == ([sha256.Size]byte{}) {
		return nil, errors.New("invalid Trino coordinator deployment")
	}
	transportTLS := config.Clone()
	previousVerify := transportTLS.VerifyConnection
	transportTLS.VerifyConnection = func(state tls.ConnectionState) error {
		if len(state.VerifiedChains) == 0 || sha256.Sum256(state.VerifiedChains[0][0].Raw) != pin {
			return errors.New("unregistered Trino coordinator certificate")
		}
		if previousVerify != nil {
			return previousVerify(state)
		}
		return nil
	}
	client := &http.Client{
		Transport:     &http.Transport{TLSClientConfig: transportTLS, IdleConnTimeout: 30 * time.Second},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return &Coordinator{endpoint: u, client: client, callback: callback, pin: pin, deployment: deployment}, nil
}

// Result retains the native column types and exact JSON values until the caller
// has performed its final source-authorization check.
type Result struct {
	Columns []struct{ Name, Type string }
	Rows    [][]json.RawMessage
}

type StatementTiming struct {
	Validation bool
	QueryID    string
	Elapsed    time.Duration
	Success    bool
}

// Only correlate standard coordinator-generated IDs. Never log arbitrary page text.
var nativeQueryID = regexp.MustCompile(`^[0-9]{8}_[0-9]{6}_[0-9]{5,8}_[a-z0-9]{5}$`)

// run prepares with EXPLAIN VALIDATE (expected == nil), or executes exactly the
// submitted SQL against its frozen read set. Both phases consume the terminal page.
func (c *Coordinator) run(ctx context.Context, sql string, catalogs []string, expected Reads, limit int) (Reads, *Result, error) {
	if _, ok := ctx.Deadline(); !ok || limit < 0 {
		return nil, nil, errors.New("Trino query requires a deadline and result limit")
	}
	if expected == nil {
		sql = "EXPLAIN (TYPE VALIDATE) " + sql
	}
	start := time.Now()
	var id string
	var result *Result
	if expected != nil {
		result = &Result{}
	}
	facts, err := c.callback.statement(ctx, c.pin, c.deployment, catalogs, expected, c.submit(ctx, sql, limit, result, &id))
	if c.OnStatement != nil {
		c.OnStatement(ctx, StatementTiming{
			Validation: expected == nil, QueryID: id, Elapsed: time.Since(start), Success: err == nil,
		})
	}
	if err != nil {
		return nil, nil, err
	}
	return facts, result, nil
}

// submit binds one HTTP exchange to a single phase. Only business execution retains rows.
func (c *Coordinator) submit(ctx context.Context, sql string, limit int, result *Result, observedID *string) func(string) (string, error) {
	return func(key string) (queryID string, err error) {
		next := c.endpoint.ResolveReference(&url.URL{Path: "/v1/statement"})
		method := http.MethodPost
		var body io.Reader = strings.NewReader(sql)
		defer func() {
			if err != nil && method == http.MethodGet && next != nil {
				cleanup, cancel := context.WithTimeout(context.Background(), 3*time.Second)
				defer cancel()
				req, _ := http.NewRequestWithContext(cleanup, http.MethodDelete, next.String(), nil)
				if resp, e := c.client.Do(req); e == nil {
					resp.Body.Close()
				}
			}
		}()
		for next != nil {
			req, err := http.NewRequestWithContext(ctx, method, next.String(), body)
			if err != nil {
				return "", err
			}
			if method == http.MethodPost {
				req.Header.Set("X-Trino-User", "addp-develop")
				req.Header.Set("X-Trino-Source", "ADDP Develop")
				req.Header.Set("X-Trino-Extra-Credential", "addp_phase="+key)
			}
			resp, err := c.client.Do(req)
			if err != nil {
				if ctx.Err() != nil {
					return "", ctx.Err()
				}
				return "", errors.New("Trino coordinator request failed")
			}
			var page struct {
				ID, NextURI string
				Columns     []struct{ Name, Type string }
				Data        [][]json.RawMessage
				Error       *struct{ ErrorName, Message string }
			}
			if resp.StatusCode == http.StatusOK {
				err = json.NewDecoder(resp.Body).Decode(&page)
			}
			resp.Body.Close()
			if err != nil || page.ID == "" || queryID != "" && queryID != page.ID {
				return "", errors.New("Trino statement did not complete")
			}
			if queryID == "" && nativeQueryID.MatchString(page.ID) {
				*observedID = page.ID
			}
			if page.Error != nil {
				switch page.Error.ErrorName {
				case "JDBC_ERROR":
					switch page.Error.Message {
					case "ADDP_SOURCE_READ_DENIED":
						return "", SourceReadDenied
					case "ADDP_SOURCE_CONNECTION_FAILED":
						return "", SourceConnectionFailed
					case "uncertified ordinary table":
						return "", SourceRelationUnsupported
					}
				case "TYPE_MISMATCH":
					return "", TypeMismatch
				}
				if result == nil && page.Error.ErrorName == "TABLE_NOT_FOUND" {
					return "", ErrSourceTableUnavailable
				}
				// Trino 484 ClusterSizeMonitor shares this error code with other
				// resource failures. Only its zero-worker report identifies this case.
				if page.Error.ErrorName == "GENERIC_INSUFFICIENT_RESOURCES" &&
					strings.HasPrefix(page.Error.Message, "Insufficient active worker nodes. Waited ") &&
					strings.HasSuffix(page.Error.Message, ", but only 0 workers are active") {
					return "", ErrNoAvailableWorker
				}
				return "", errors.New("Trino statement did not complete")
			}
			queryID = page.ID
			next = nil
			if page.NextURI != "" {
				u, e := url.Parse(page.NextURI)
				if e != nil || u.Scheme != c.endpoint.Scheme || u.Host != c.endpoint.Host || u.User != nil || u.Fragment != "" {
					return "", errors.New("Trino returned an unbound continuation")
				}
				next = u
			}
			method, body = http.MethodGet, nil
			if result != nil {
				if len(result.Columns) == 0 {
					result.Columns = page.Columns
				}
				for _, row := range page.Data {
					if len(row) != len(result.Columns) {
						return "", errors.New("invalid Trino result shape")
					}
					if len(result.Rows) < limit {
						result.Rows = append(result.Rows, row)
					}
				}
			}
		}
		return queryID, nil
	}
}

// WarmValidation never accepts SQL or a catalog. Its short-lived capability
// cannot authorize a catalog lookup or a table read, even on a faulty coordinator.
func (c *Coordinator) WarmValidation(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	key, release := c.callback.register(ctx, c.pin, c.deployment.digest, func(op, _ string, _ Resource) bool { return op == "ExecuteQuery" })
	defer release()
	var id string
	_, err := c.submit(ctx, "EXPLAIN (TYPE VALIDATE) SELECT 1", 0, nil, &id)(key)
	return err
}

// ApprovedSources reports the exact source engines and catalog names in the deployment.
func (c *Coordinator) ApprovedSources() map[uint]Source {
	sources := make(map[uint]Source, len(c.deployment.sources))
	for _, source := range c.deployment.sources {
		sources[source.EngineID] = source.clone()
	}
	return sources
}

// Catalogs returns the approved deployment's catalog names for the selected
// source engines. An empty source set is used during native preparation only.
func (c *Coordinator) Catalogs(sourceIDs []uint) []string {
	catalogs := make([]string, 0, len(c.deployment.sources))
	for name, source := range c.deployment.sources {
		if len(sourceIDs) == 0 || slices.Contains(sourceIDs, source.EngineID) {
			catalogs = append(catalogs, name)
		}
	}
	slices.Sort(catalogs)
	return catalogs
}

// ApprovalDigest identifies the approved route, certificate and source manifest.
func (c *Coordinator) ApprovalDigest() string {
	identity := sha256.New()
	identity.Write(c.pin[:])
	identity.Write([]byte(c.deployment.digest))
	identity.Write([]byte(c.endpoint.String()))
	return hex.EncodeToString(identity.Sum(nil))
}

func (c *Coordinator) Close() { c.client.CloseIdleConnections() }
