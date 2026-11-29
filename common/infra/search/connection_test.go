package search

import "testing"

func TestSearchConnectionSelectsOneProvider(t *testing.T) {
	t.Setenv("MEILISEARCH_URL", "http://same-host/")
	t.Setenv("MEILISEARCH_MASTER_KEY", "meili-key")
	t.Setenv("ADDP_ELASTICSEARCH_URL", "http://same-host")
	t.Setenv("ADDP_ELASTICSEARCH_MANAGER_USER", "manager")
	t.Setenv("ADDP_ELASTICSEARCH_MANAGER_PASSWORD", "es-key")
	t.Setenv("ADDP_INFRA_SEARCH_PROVIDER", "")
	m, err := FromEnvironment("manager")
	if err != nil || m.Provider != Meilisearch || m.Secret != "meili-key" || m.User != "" || m.BindingTarget() != "http://same-host" {
		t.Fatal("incorrect default binding")
	}
	t.Setenv("ADDP_INFRA_SEARCH_PROVIDER", Elasticsearch)
	e, err := FromEnvironment("manager")
	if err != nil || e.User != "manager" || e.Secret != "es-key" || e.BindingTarget() == m.BindingTarget() {
		t.Fatal("incorrect Elasticsearch binding")
	}
	t.Setenv("ADDP_ELASTICSEARCH_URL", "")
	e, err = FromEnvironment("manager")
	if err != nil || e.Endpoint != "" || e.BindingTarget() != "" {
		t.Fatal("unset Elasticsearch endpoint used another provider")
	}
	t.Setenv("ADDP_INFRA_SEARCH_PROVIDER", "unknown")
	if _, err := FromEnvironment("manager"); err == nil {
		t.Fatal("unknown provider accepted")
	}
}

func TestCatalogSearchUsesOnlyItsDeploymentCredential(t *testing.T) {
	t.Setenv("MEILISEARCH_MASTER_KEY", "deployment-secret")
	t.Setenv("ADDP_MEILISEARCH_CATALOG_KEY", "catalog-key")
	t.Setenv("ADDP_INFRA_SEARCH_PROVIDER", Meilisearch)
	c, err := FromEnvironment("catalog")
	if err != nil || c.Secret != "catalog-key" {
		t.Fatal("missing Catalog key")
	}
	t.Setenv("ADDP_MEILISEARCH_CATALOG_KEY", "")
	c, err = FromEnvironment("catalog")
	if err != nil || c.Secret != "" {
		t.Fatal("empty Catalog key used another identity")
	}
}
