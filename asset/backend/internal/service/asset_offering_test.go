package service

import "testing"

func TestValidateOfferingInputsAcceptsServiceTileOffering(t *testing.T) {
	got, err := validateOfferingInputs([]AssetOfferingInput{{
		OfferingKey: "tile", ProviderModule: "service", ResourceType: "tile_service",
		ResourceIdentity: "53", ResourceVersion: "1", ContractFingerprint: "sha256:tile",
	}})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].OfferingKey != "tile" || got[0].ResourceType != "tile_service" || got[0].Status != "active" {
		t.Fatalf("offering = %+v", got)
	}
}

func TestValidateOfferingInputsRejectsMismatchedTileOffering(t *testing.T) {
	for _, input := range []AssetOfferingInput{
		{OfferingKey: "query", ProviderModule: "service", ResourceType: "tile_service", ResourceIdentity: "53", ResourceVersion: "1", ContractFingerprint: "sha256:tile"},
		{OfferingKey: "tile", ProviderModule: "service", ResourceType: "query_service", ResourceIdentity: "53", ResourceVersion: "1", ContractFingerprint: "sha256:query"},
		{OfferingKey: "tile", ProviderModule: "workbench", ResourceType: "tile_service", ResourceIdentity: "53", ResourceVersion: "1", ContractFingerprint: "sha256:tile"},
	} {
		if _, err := validateOfferingInputs([]AssetOfferingInput{input}); err == nil {
			t.Fatalf("input %+v should be rejected", input)
		}
	}
}
