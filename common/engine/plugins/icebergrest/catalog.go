// Package icebergrest reads native Iceberg REST Catalog metadata.
package icebergrest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Connection identifies the catalog and the administrator-selected warehouse location.
type Connection struct {
	URI, Warehouse, OAuthURI, ClientID, ClientSecret, Scope string
	Bucket, Prefix                                          string
}

type Catalog struct {
	base, token, bucket, prefix, separator string
	http                                   *http.Client
}

func endpoint(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("invalid Iceberg REST endpoint")
	}
	return strings.TrimRight(u.String(), "/"), nil
}

func Open(ctx context.Context, conn Connection) (*Catalog, error) {
	base, err := endpoint(conn.URI)
	if err != nil {
		return nil, err
	}
	if conn.Warehouse == "" || conn.ClientID == "" || conn.ClientSecret == "" || conn.Bucket == "" || strings.ContainsAny(conn.Bucket, "/?#") {
		return nil, errors.New("incomplete Iceberg warehouse connection")
	}
	tokenURL := base + "/v1/oauth/tokens"
	if conn.OAuthURI != "" {
		tokenURL, err = endpoint(conn.OAuthURI)
		if err != nil {
			return nil, err
		}
	}
	c := &Catalog{base: base + "/v1", bucket: conn.Bucket, prefix: strings.Trim(conn.Prefix, "/"), separator: "\x1f", http: &http.Client{Timeout: 30 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	form := url.Values{"grant_type": {"client_credentials"}, "client_id": {conn.ClientID}, "client_secret": {conn.ClientSecret}}
	if conn.Scope != "" {
		form.Set("scope", conn.Scope)
	}
	var auth struct {
		Token string `json:"access_token"`
		Type  string `json:"token_type"`
	}
	if err = c.request(ctx, tokenURL, form, &auth); err != nil {
		return nil, err
	}
	if auth.Token == "" || !strings.EqualFold(auth.Type, "bearer") {
		return nil, errors.New("invalid Iceberg OAuth response")
	}
	c.token = auth.Token
	var config struct{ Defaults, Overrides map[string]string }
	if err = c.request(ctx, c.base+"/config?"+url.Values{"warehouse": {conn.Warehouse}}.Encode(), nil, &config); err != nil {
		return nil, err
	}
	properties := config.Defaults
	if properties == nil {
		properties = make(map[string]string)
	}
	for k, v := range config.Overrides {
		properties[k] = v
	}
	if prefix := properties["prefix"]; prefix != "" {
		for _, segment := range strings.Split(prefix, "/") {
			if segment == "" || segment == "." || segment == ".." {
				return nil, errors.New("invalid Iceberg catalog prefix")
			}
			c.base += "/" + url.PathEscape(segment)
		}
	}
	if sep := properties["namespace-separator"]; sep != "" {
		c.separator, err = url.PathUnescape(sep)
		if err != nil || c.separator == "" {
			return nil, errors.New("invalid Iceberg namespace separator")
		}
	}
	return c, nil
}

func (c *Catalog) request(ctx context.Context, uri string, form url.Values, out any, delegation ...string) error {
	method := http.MethodGet
	var body io.Reader
	if form != nil {
		method = http.MethodPost
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, method, uri, body)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if len(delegation) != 0 {
		req.Header.Set("X-Iceberg-Access-Delegation", delegation[0])
	}
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	} else {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("Iceberg REST request returned HTTP %d", resp.StatusCode)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

type Identifier struct {
	Namespace []string `json:"namespace"`
	Name      string   `json:"name"`
}

func (c *Catalog) namespace(parts []string) (string, error) {
	for _, part := range parts {
		if part == "" || part == "." || part == ".." || strings.Contains(part, c.separator) {
			return "", errors.New("invalid Iceberg namespace segment")
		}
	}
	return strings.Join(parts, c.separator), nil
}

type listing struct {
	Namespaces  [][]string   `json:"namespaces"`
	Identifiers []Identifier `json:"identifiers"`
	Next        string       `json:"next-page-token"`
}

func (c *Catalog) pages(ctx context.Context, path string, q url.Values, visit func(listing) error) error {
	seen := map[string]bool{}
	for {
		var page listing
		if err := c.request(ctx, c.base+path+"?"+q.Encode(), nil, &page); err != nil {
			return err
		}
		if err := visit(page); err != nil {
			return err
		}
		if page.Next == "" {
			return nil
		}
		if seen[page.Next] {
			return errors.New("Iceberg catalog repeated a page token")
		}
		seen[page.Next] = true
		q.Set("pageToken", page.Next)
	}
}

func (c *Catalog) Namespaces(ctx context.Context, parent []string) ([][]string, error) {
	name, err := c.namespace(parent)
	if err != nil {
		return nil, err
	}
	q := url.Values{}
	if name != "" {
		q.Set("parent", name)
	}
	var entries [][]string
	err = c.pages(ctx, "/namespaces", q, func(page listing) error {
		if page.Namespaces == nil {
			return errors.New("Iceberg response omitted namespaces")
		}
		for _, ns := range page.Namespaces {
			if len(ns) != len(parent)+1 || !slices.Equal(ns[:len(parent)], parent) {
				return errors.New("Iceberg returned a namespace outside its parent")
			}
			if _, err := c.namespace(ns); err != nil {
				return err
			}
			entries = append(entries, ns)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return entries, nil
}

func (c *Catalog) Tables(ctx context.Context, ns []string) ([]Identifier, error) {
	name, err := c.namespace(ns)
	if err != nil {
		return nil, err
	}
	if name == "" {
		return nil, errors.New("Iceberg table requires a namespace")
	}
	var entries []Identifier
	err = c.pages(ctx, "/namespaces/"+url.PathEscape(name)+"/tables", url.Values{}, func(page listing) error {
		if page.Identifiers == nil {
			return errors.New("Iceberg response omitted identifiers")
		}
		for _, id := range page.Identifiers {
			if !slices.Equal(id.Namespace, ns) || id.Name == "" || id.Name == "." || id.Name == ".." {
				return errors.New("invalid Iceberg table identifier")
			}
			entries = append(entries, id)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return entries, nil
}

type snapshotRef struct {
	ID int64 `json:"snapshot-id"`
}
type metadataLogEntry struct {
	Location string `json:"metadata-file"`
}

// Table projects native catalog facts only. LoadTable may also return temporary
// credentials and reader configuration, which must never enter metadata storage.
type Table struct {
	MetadataLocation string `json:"metadata-location"`
	Metadata         struct {
		Version     int                `json:"format-version"`
		UUID        uuid.UUID          `json:"table-uuid"`
		Location    string             `json:"location"`
		Snapshot    *int64             `json:"current-snapshot-id"`
		Snapshots   []snapshotRef      `json:"snapshots"`
		MetadataLog []metadataLogEntry `json:"metadata-log"`
		SchemaID    int                `json:"current-schema-id"`
		Schemas     []json.RawMessage  `json:"schemas"`
		SpecID      int                `json:"default-spec-id"`
		Specs       []json.RawMessage  `json:"partition-specs"`
	} `json:"metadata"`
}

func (c *Catalog) contains(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "s3" || u.Host != c.bucket || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	key := strings.TrimPrefix(u.Path, "/")
	for _, segment := range strings.Split(key, "/") {
		if segment == "." || segment == ".." || segment == "" {
			return false
		}
	}
	return c.prefix == "" || key == c.prefix || strings.HasPrefix(key, c.prefix+"/")
}

func (c *Catalog) LoadTable(ctx context.Context, id Identifier) (*Table, error) {
	var table Table
	if err := c.load(ctx, id, &table); err != nil {
		return nil, err
	}
	if err := c.validateTable(&table); err != nil {
		return nil, err
	}
	return &table, nil
}

func (c *Catalog) load(ctx context.Context, id Identifier, out any, delegation ...string) error {
	name, err := c.namespace(id.Namespace)
	if err != nil {
		return err
	}
	if name == "" || id.Name == "" || id.Name == "." || id.Name == ".." {
		return errors.New("invalid Iceberg table identifier")
	}
	return c.request(ctx, c.base+"/namespaces/"+url.PathEscape(name)+"/tables/"+url.PathEscape(id.Name), nil, out, delegation...)
}

func (c *Catalog) validateTable(table *Table) error {
	m := table.Metadata
	if m.Version != 2 || m.UUID == uuid.Nil || len(m.Schemas) == 0 || len(m.Specs) == 0 {
		return errors.New("invalid or unsupported Iceberg v2 metadata")
	}
	if !c.contains(table.MetadataLocation) || !c.contains(m.Location) {
		return errors.New("Iceberg table location is outside the bound warehouse")
	}
	return nil
}
