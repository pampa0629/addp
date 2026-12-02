package plugin

import (
	"fmt"
	"slices"
	"strings"
)

// ServingCapabilities lists independently publishable source/object/protocol combinations.
type ServingCapabilities struct {
	Publications []ServingPublication `json:"publications"`
}

type ServingPublication struct {
	SourceType  string   `json:"source_type"`
	ObjectType  string   `json:"object_type"`
	ServiceType string   `json:"service_type"`
	Protocol    string   `json:"protocol"`
	Version     string   `json:"version,omitempty"`
	Operations  []string `json:"operations"`
}

// Supports checks one complete combination, including all operations requested by the publisher.
func (s *ServingCapabilities) Supports(request ServingPublication) bool {
	if s == nil {
		return false
	}
	for _, capability := range s.Publications {
		if capability.identity() != request.identity() {
			continue
		}
		for _, operation := range request.Operations {
			if !slices.Contains(capability.Operations, operation) {
				return false
			}
		}
		return true
	}
	return false
}

func (p ServingPublication) identity() [5]string {
	return [5]string{p.SourceType, p.ObjectType, p.ServiceType, p.Protocol, p.Version}
}

func (s *ServingCapabilities) validate() error {
	if s == nil {
		return nil
	}
	if len(s.Publications) == 0 {
		return fmt.Errorf("serving.publications must contain at least one publication")
	}
	seen := make(map[[5]string]bool)
	for _, p := range s.Publications {
		key := p.identity()
		for _, field := range key[:4] {
			if strings.TrimSpace(field) == "" {
				return fmt.Errorf("serving publication requires source_type, object_type, service_type and protocol")
			}
		}
		if seen[key] || len(p.Operations) == 0 {
			return fmt.Errorf("serving publication %q must be unique and declare operations", key)
		}
		seen[key] = true
		operations := make(map[string]bool)
		for _, op := range p.Operations {
			if strings.TrimSpace(op) == "" || operations[op] {
				return fmt.Errorf("serving publication %q has an empty or duplicate operation", key)
			}
			operations[op] = true
		}
	}
	return nil
}
