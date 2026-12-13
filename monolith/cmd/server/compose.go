package main

import (
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
)

type serviceTemplate struct {
	Environment []string
	Healthcheck struct{ Test []string }
}

// writeCompose reads the uninterpolated root Compose model at packaging time.
// Only runtime environment templates and readiness checks cross into the bundle.
func writeCompose(input io.Reader, output io.Writer, image string) error {
	var template struct{ Services map[string]json.RawMessage }
	if err := json.NewDecoder(input).Decode(&template); err != nil {
		return err
	}
	names := []string{"system-backend"}
	for name := range modules() {
		if name != "gateway" {
			name += "-backend"
		}
		names = append(names, name)
	}
	sort.Strings(names)

	env := map[string]string{
		"SERVICE_HOST":                       "monolith",
		"ENV":                                "production",
		"REDIS_PASSWORD":                     "${REDIS_PASSWORD:?required}",
		"ADDP_OBSERVABILITY_LOGS_ENABLED":    "false",
		"ADDP_OBSERVABILITY_METRICS_ENABLED": "false",
	}
	var checks []string
	for _, name := range names {
		var svc serviceTemplate
		if err := json.Unmarshal(template.Services[name], &svc); err != nil {
			return fmt.Errorf("%s: invalid service template: %w", name, err)
		}
		test := svc.Healthcheck.Test
		if len(svc.Environment) == 0 || len(test) != 2 || test[0] != "CMD-SHELL" || !strings.Contains(test[1], "/health/ready") {
			return fmt.Errorf("%s: missing environment or readiness template", name)
		}
		checks = append(checks, "("+test[1]+")")
		for _, entry := range svc.Environment {
			key, value, ok := strings.Cut(entry, "=")
			if !ok || key == "" {
				return fmt.Errorf("%s: implicit environment values are not supported", name)
			}
			switch key {
			case "PORT", "DB_SCHEMA", "SERVICE_HOST", "ENV", "REDIS_PASSWORD",
				"ADDP_OBSERVABILITY_LOGS_ENABLED", "ADDP_OBSERVABILITY_METRICS_ENABLED":
				continue
			}
			if prev, exists := env[key]; exists && prev != value {
				return fmt.Errorf("%s: conflicting environment template for %s", name, key)
			}
			env[key] = value
		}
	}
	service := map[string]any{
		"image": image, "pull_policy": "never",
		"environment":       env,
		"ports":             []string{"127.0.0.1::8000"},
		"networks":          map[string]any{"ingress": struct{}{}, "site": map[string]any{"aliases": names}},
		"security_opt":      []string{"no-new-privileges:true"},
		"stop_grace_period": "45s",
		"healthcheck": map[string]any{
			"test":     []string{"CMD-SHELL", strings.Join(checks, " && ")},
			"interval": "15s", "timeout": "10s", "start_period": "60s", "retries": 4,
		},
	}
	encoder := json.NewEncoder(output)
	encoder.SetIndent("", "  ")
	encoder.SetEscapeHTML(false)
	return encoder.Encode(map[string]any{
		"services": map[string]any{"monolith": service},
		"networks": map[string]any{"ingress": struct{}{}, "site": map[string]any{
			"name": "${ADDP_MONOLITH_NETWORK:?dedicated network required}", "external": true,
		}},
	})
}
