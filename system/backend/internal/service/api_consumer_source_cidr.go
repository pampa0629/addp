package service

import (
	"fmt"
	"net"
	"strings"
)

const maxAPIConsumerSourceCIDRs = 64

func normalizeAPIConsumerSourceCIDRs(values []string) ([]string, error) {
	if len(values) > maxAPIConsumerSourceCIDRs {
		return nil, fmt.Errorf("allowed_source_cidrs cannot contain more than %d entries", maxAPIConsumerSourceCIDRs)
	}
	result := make([]string, 0, len(values))
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			return nil, fmt.Errorf("allowed_source_cidrs cannot contain an empty entry")
		}
		ip, network, err := net.ParseCIDR(value)
		if err != nil || ip == nil || network == nil {
			return nil, fmt.Errorf("allowed_source_cidrs contains invalid CIDR %q", value)
		}
		if ones, bits := network.Mask.Size(); ones == 0 || bits == 0 {
			return nil, fmt.Errorf("allowed_source_cidrs cannot allow the whole address space")
		}
		canonical := network.String()
		if _, exists := seen[canonical]; exists {
			continue
		}
		seen[canonical] = struct{}{}
		result = append(result, canonical)
	}
	return result, nil
}

func apiConsumerSourceIPAllowed(cidrs []string, sourceIP string) bool {
	if len(cidrs) == 0 {
		return true
	}
	ip := net.ParseIP(strings.TrimSpace(sourceIP))
	if ip == nil {
		return false
	}
	for _, value := range cidrs {
		_, network, err := net.ParseCIDR(value)
		if err == nil && network.Contains(ip) {
			return true
		}
	}
	return false
}
