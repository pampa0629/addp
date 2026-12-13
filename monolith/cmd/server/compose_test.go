package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestComposeBundle(t *testing.T) {
	t.Setenv("REDIS_PASSWORD", "test-only-secret")
	services := make(map[string]serviceTemplate)
	for name := range modules() {
		if name != "gateway" {
			name += "-backend"
		}
		services[name] = serviceTemplate{}
	}
	services["system-backend"] = serviceTemplate{}
	for name := range services {
		svc := serviceTemplate{Environment: []string{
			"PORT=8000", "DB_SCHEMA=" + name, "SERVICE_HOST=" + name, "REDIS_PASSWORD=${REDIS_PASSWORD}",
			"SHARED=${SAMPLE:-a=b}", "ONLY_" + name + "=module",
		}}
		svc.Healthcheck.Test = []string{"CMD-SHELL", "probe " + name + "/health/ready"}
		services[name] = svc
	}
	var out bytes.Buffer
	render := func() error {
		out.Reset()
		all := map[string]any{"transfer-bounded-worker": map[string]any{"environment": map[string]string{"WORKER": "true"}}}
		for name, svc := range services {
			all[name] = svc
		}
		input, err := json.Marshal(map[string]any{"services": all})
		if err != nil {
			t.Fatal(err)
		}
		return writeCompose(bytes.NewReader(input), &out, "addp-monolith:test")
	}
	if err := render(); err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Services map[string]struct {
			Image       string
			Environment map[string]string
			Networks    map[string]struct{ Aliases []string }
			Healthcheck struct{ Test []string }
			Ports       []string
		}
	}
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	s := doc.Services["monolith"]
	env := s.Environment
	if len(doc.Services) != 1 || s.Image != "addp-monolith:test" ||
		len(s.Ports) != 1 || s.Ports[0] != "127.0.0.1::8000" ||
		env["SERVICE_HOST"] != "monolith" || env["SHARED"] != "${SAMPLE:-a=b}" ||
		env["PORT"] != "" || env["DB_SCHEMA"] != "" || strings.Contains(out.String(), "test-only-secret") {
		t.Fatalf("unexpected service: %+v", s)
	}
	aliases := s.Networks["site"].Aliases
	if len(aliases) != len(services) || len(s.Healthcheck.Test) != 2 {
		t.Fatal("incomplete module coverage")
	}
	for _, name := range aliases {
		if env["ONLY_"+name] != "module" || !strings.Contains(s.Healthcheck.Test[1], name+"/health/ready") {
			t.Fatalf("missing module %s", name)
		}
	}
	svc := services["gateway"]
	svc.Environment = append(svc.Environment, "SHARED=confidential")
	services["gateway"] = svc
	if err := render(); err == nil || !strings.Contains(err.Error(), "SHARED") || strings.Contains(err.Error(), "confidential") || out.Len() != 0 {
		t.Fatalf("unsafe conflict: %v", err)
	}
	delete(services, "gateway")
	if err := render(); err == nil || out.Len() != 0 {
		t.Fatal("missing gateway accepted")
	}
}
