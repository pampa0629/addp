package plugin

import "testing"

func TestServingPublicationMatchesOneCombination(t *testing.T) {
	wms := ServingPublication{"workspace", "map", "map", "wms", "1.1.1", []string{"GetMap", "GetCapabilities"}}
	wfs := ServingPublication{"workspace", "dataset", "feature", "wfs", "2.0.0", []string{"GetFeature"}}
	caps := EngineCapabilities{Serving: &ServingCapabilities{Publications: []ServingPublication{wms, wfs}}}
	raw, err := MarshalEngineCapabilities(caps)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ParseEngineCapabilities(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Serving.Supports(wms) || !got.Serving.Supports(wfs) {
		t.Fatal("valid publications lost in round trip")
	}
	mixed := wms
	mixed.Operations = []string{"GetFeature"}
	if got.Serving.Supports(mixed) {
		t.Fatal("WFS operation admitted on WMS map")
	}
	mixed = wfs
	mixed.ObjectType = "map"
	if got.Serving.Supports(mixed) {
		t.Fatal("map admitted as dataset")
	}
	caps.Serving.Publications = append(caps.Serving.Publications, wms)
	if _, err := MarshalEngineCapabilities(caps); err == nil {
		t.Fatal("duplicate combination admitted")
	}
}
