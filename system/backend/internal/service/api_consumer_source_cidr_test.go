package service

import "testing"

func TestNormalizeAPIConsumerSourceCIDRsCanonicalizesAndRejectsWholeAddressSpace(t *testing.T) {
	got, err := normalizeAPIConsumerSourceCIDRs([]string{" 192.0.2.18/24 ", "192.0.2.0/24", "2001:db8::1/64"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != "192.0.2.0/24" || got[1] != "2001:db8::/64" {
		t.Fatalf("normalized CIDRs = %#v", got)
	}
	if _, err := normalizeAPIConsumerSourceCIDRs([]string{"0.0.0.0/0"}); err == nil {
		t.Fatal("whole IPv4 address space was accepted")
	}
	if _, err := normalizeAPIConsumerSourceCIDRs([]string{"::/0"}); err == nil {
		t.Fatal("whole IPv6 address space was accepted")
	}
}

func TestAPIConsumerSourceIPAllowed(t *testing.T) {
	if !apiConsumerSourceIPAllowed(nil, "not-an-ip") {
		t.Fatal("empty policy should allow an unparsed source")
	}
	policy := []string{"192.0.2.0/24", "2001:db8::/64"}
	for _, source := range []string{"192.0.2.18", "2001:db8::42"} {
		if !apiConsumerSourceIPAllowed(policy, source) {
			t.Fatalf("source %s was rejected", source)
		}
	}
	if apiConsumerSourceIPAllowed(policy, "198.51.100.9") || apiConsumerSourceIPAllowed(policy, "") {
		t.Fatal("source outside policy was accepted")
	}
}
