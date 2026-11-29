// Package search selects the connection to the platform's full-text search service.
// Each search owner defines its mappings, queries, write receipts and access checks.
package search

import (
	"fmt"
	"net/url"
	"os"
	"strings"
)

const (
	Meilisearch   = "meilisearch"
	Elasticsearch = "elasticsearch"
)

type Connection struct {
	Provider string
	Endpoint string
	User     string
	Secret   string
}

func FromEnvironment(owner string) (Connection, error) {
	c := Connection{Provider: strings.TrimSpace(os.Getenv("ADDP_INFRA_SEARCH_PROVIDER"))}
	switch c.Provider {
	case "", Meilisearch:
		c.Provider = Meilisearch
		c.Endpoint = os.Getenv("MEILISEARCH_URL")
		if owner == "manager" {
			c.Secret = os.Getenv("MEILISEARCH_MASTER_KEY")
		} else {
			c.Secret = os.Getenv("ADDP_MEILISEARCH_" + strings.ToUpper(owner) + "_KEY")
		}
	case Elasticsearch:
		c.Endpoint = os.Getenv("ADDP_ELASTICSEARCH_URL")
		prefix := "ADDP_ELASTICSEARCH_" + strings.ToUpper(owner)
		c.User = os.Getenv(prefix + "_USER")
		c.Secret = os.Getenv(prefix + "_PASSWORD")
	default:
		return Connection{}, fmt.Errorf("unsupported platform search provider %q", c.Provider)
	}
	c.Endpoint = strings.TrimRight(strings.TrimSpace(c.Endpoint), "/")
	if c.Endpoint != "" {
		u, err := url.Parse(c.Endpoint)
		if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "https" && u.Scheme != "http") {
			return Connection{}, fmt.Errorf("invalid platform search endpoint")
		}
	}
	return c, nil
}

// BindingTarget is persisted only as a digest. Meilisearch keeps its original
// endpoint identity. Other providers own separate namespaces at the same URL.
func (c Connection) BindingTarget() string {
	if c.Provider == Elasticsearch && c.Endpoint != "" {
		return Elasticsearch + "+" + c.Endpoint
	}
	return c.Endpoint
}
