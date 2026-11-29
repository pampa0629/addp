package search

import (
	"os"
	"slices"
	"testing"
	"time"
)

func TestPlatformAssetSearchProviders(t *testing.T) {
	if os.Getenv("ADDP_PLATFORM_ASSET_SEARCH_TEST") != "1" {
		t.Skip("run make test-common-elasticsearch --test platform-asset")
	}
	for _, provider := range []string{"elasticsearch", "meilisearch"} {
		t.Run(provider, func(t *testing.T) {
			t.Setenv("ADDP_INFRA_SEARCH_PROVIDER", provider)
			index, err := OpenAssetSearchIndex(os.Getenv("ASSET_SEARCH_INDEX"))
			if err != nil || !index.Enabled() {
				t.Fatalf("open Asset search: %v", err)
			}
			testAssetSearchProvider(t, index)
		})
	}
}

func testAssetSearchProvider(t *testing.T, index *Indexer) {
	t.Helper()
	category := int64(17)
	asset := AssetIndexDoc{ID: 1, TenantID: 7, Name: "订单 Orders", TypeCode: "data", CategoryID: &category, Status: "published"}
	uncategorized := asset
	uncategorized.ID, uncategorized.CategoryID = 2, nil
	foreign := asset
	foreign.ID, foreign.TenantID = 3, 8
	offline := asset
	offline.ID, offline.Status = 4, "offline"
	if err := index.ReplaceAssets([]AssetIndexDoc{asset, uncategorized, foreign, offline}); err != nil {
		t.Fatal(err)
	}
	check := func(categories []int64, limit, offset int64, total int64, want ...int64) []int64 {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for {
			got, err := index.Search(7, "订单", "data", categories, limit, offset)
			if err != nil {
				t.Fatal(err)
			}
			ids := slices.Clone(got.IDs)
			slices.Sort(ids)
			if got.Total == total && slices.Equal(ids, want) {
				return got.IDs
			}
			if time.Now().After(deadline) {
				t.Fatalf("hits=%+v, expected ids=%v total=%d", got, want, total)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	order := check(nil, 10, 0, 2, 1, 2)
	check(nil, 1, 0, 2, order[0])
	check(nil, 1, 1, 2, order[1])
	check([]int64{17}, 10, 0, 1, 1)
	check([]int64{-1}, 10, 0, 1, 2)
	index.UpdateStatus(1, "offline")
	check(nil, 10, 0, 1, 2)
	index.DeleteAsset(2)
	check(nil, 10, 0, 0)
	index.UpsertAsset(&asset)
	check(nil, 10, 0, 1, 1)
}
