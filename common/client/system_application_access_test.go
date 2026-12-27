package client

import "testing"

func TestAPIConsumerCredentialValidationResponseAllowsSourceIP(t *testing.T) {
	info := &APIConsumerCredentialValidationResponse{AllowedSourceCIDRs: []string{"192.0.2.0/24", "2001:db8::/64"}}
	if !info.AllowsSourceIP("192.0.2.18") || !info.AllowsSourceIP("2001:db8::42") {
		t.Fatal("source inside credential policy was rejected")
	}
	if info.AllowsSourceIP("198.51.100.9") || info.AllowsSourceIP("") {
		t.Fatal("source outside credential policy was accepted")
	}
	if !(&APIConsumerCredentialValidationResponse{}).AllowsSourceIP("not-an-ip") {
		t.Fatal("empty source policy should allow any source")
	}
}
