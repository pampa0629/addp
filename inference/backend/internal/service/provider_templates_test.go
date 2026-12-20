package service

import "testing"

func TestProviderTemplatesOnlyDescribeSupportedAdapters(t *testing.T) {
	templates := ListProviderTemplates()
	if len(templates) < 8 {
		t.Fatalf("template count = %d, want a useful built-in catalog", len(templates))
	}
	foundMultimodal := false
	foundStrata := false
	for _, template := range templates {
		if template.Code == "" || template.Category == "" || template.AdapterType == "" {
			t.Fatalf("invalid provider template: %+v", template)
		}
		if template.AdapterType != AdapterOpenAICompatible && template.AdapterType != AdapterDashScopeMultimodal {
			t.Fatalf("template %s exposes unsupported adapter %s", template.Code, template.AdapterType)
		}
		if template.Code == "dashscope-multimodal" {
			foundMultimodal = true
			if len(template.SuggestedModels) != 1 || template.SuggestedModels[0].Dimension != 2560 {
				t.Fatalf("unexpected multimodal template: %+v", template)
			}
		}
		if template.Code == "strata" {
			foundStrata = true
			if template.Category != ProviderCategoryLocal || template.AdapterType != AdapterOpenAICompatible ||
				template.DefaultEndpoint != "http://localhost:18082/v1" || template.ModelDiscovery != ModelDiscoveryOpenAI {
				t.Fatalf("unexpected Strata template: %+v", template)
			}
			if len(template.SuggestedModels) != 1 {
				t.Fatalf("Strata template suggested model count = %d, want 1", len(template.SuggestedModels))
			}
			model := template.SuggestedModels[0]
			if model.UpstreamModel != "qwen4-35b-a3b-balanced" || model.ProfileCode != "qwen4-35b-a3b-balanced" ||
				len(model.Operations) != 1 || model.Operations[0] != "chat" || len(model.Modalities) != 1 || model.Modalities[0] != "text" {
				t.Fatalf("unexpected Strata suggested model: %+v", model)
			}
		}
	}
	if !foundMultimodal {
		t.Fatal("dashscope multimodal template is missing")
	}
	if !foundStrata {
		t.Fatal("Strata template is missing")
	}
}

func TestProviderTemplateListReturnsIndependentSlices(t *testing.T) {
	first := ListProviderTemplates()
	first[0].Code = "changed"
	if len(first[2].SuggestedModels) > 0 {
		first[2].SuggestedModels[0].UpstreamModel = "changed"
		first[2].SuggestedModels[0].Operations[0] = "changed"
	}
	second := ListProviderTemplates()
	if second[0].Code == "changed" || second[2].SuggestedModels[0].UpstreamModel == "changed" || second[2].SuggestedModels[0].Operations[0] == "changed" {
		t.Fatal("provider template catalog leaked mutable shared slices")
	}
}
