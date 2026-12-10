package routing

import "testing"


func TestNormalizeDomainRejectsReservedHyphenPositions(t *testing.T) {
	for _, domain := range []string{
		"ab--cd.example",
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

func TestNormalizeDomainRejectsNonCanonicalALabels(t *testing.T) {
	for _, domain := range []string{
		"xn--",
		"xn--a.example",
		"xn--abc.example",
		"xn--bcher-kva1.example",
	} {
		if _, err := NormalizeDomain(domain); err == nil {
			t.Errorf("NormalizeDomain(%q) accepted a malformed or non-canonical A-label", domain)
		}
	}
	if got, err := NormalizeDomain("xn--bcher-kva.example"); err != nil || got != "xn--bcher-kva.example" {
		t.Fatalf("canonical A-label was rejected: got=%q err=%v", got, err)
	}
}
