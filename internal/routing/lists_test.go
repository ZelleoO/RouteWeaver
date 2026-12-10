package routing

import "testing"


func TestNormalizeDomainRejectsReservedHyphenPositions(t *testing.T) {
	for _, domain := range []string{
		"ab--cd.example",
		"a--b.example",
		"1a--b.example",
	} {
		if _, err := NormalizeDomain(domain); err == nil {
			t.Errorf("NormalizeDomain(%q) accepted a reserved IDNA hyphen pattern", domain)
		}
	}
	if got, err := NormalizeDomain("xn--e1afmkfd.xn--p1ai"); err != nil || got != "xn--e1afmkfd.xn--p1ai" {
		t.Fatalf("valid A-label was rejected: got=%q err=%v", got, err)
	}
}
