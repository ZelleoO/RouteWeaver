package routing

import (
	"testing"

	"golang.org/x/net/idna"
)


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

func TestNormalizeDomainEnforcesIDNAContextORules(t *testing.T) {
	accepted := []string{
		"l·l.example",
		"͵α.example",
		"א׳.example",
		"カ・ナ.example",
		"مثال١٢.example",
		"مثال۱۲.example",
		"xn--ll-0ea.example",
	}
	for _, domain := range accepted {
		if got, err := NormalizeDomain(domain); err != nil || got == "" {
			t.Errorf("NormalizeDomain(%q) rejected a valid ContextO label: got=%q err=%v", domain, got, err)
		}
	}

	rejected := []string{
		"a·b.example",
		"͵a.example",
		"a׳.example",
		"a״.example",
		"a・b.example",
		"مثال١۲.example",
		"xn--ab-0ea.example",
	}
	for _, domain := range rejected {
		if _, err := NormalizeDomain(domain); err == nil {
			t.Errorf("NormalizeDomain(%q) accepted an invalid ContextO label", domain)
		}
	}
}

func TestNormalizeDomainRejectsDisallowedIDNACodepointsInALabels(t *testing.T) {
	decoded, err := idna.Punycode.ToUnicode("xn--ab-fea")
	if err != nil || decoded != "a°b" {
		t.Fatalf("raw Punycode decoder did not preserve the disallowed codepoint: got=%q err=%v", decoded, err)
	}
	for _, domain := range []string{
		"xn--ab-1ca.example",
		"xn--ab-90t.example",
		"xn--ab-l13a.example",
		"xn--ab-fea.example",
		"xn--ab-0u72a.example",
		"xn--ab-jv72a.example",
		"xn--ab-z2t.example",
		"xn--ab-g5x.example",
	} {
		if _, err := NormalizeDomain(domain); err == nil {
			t.Errorf("NormalizeDomain(%q) accepted an A-label containing a disallowed IDNA codepoint", domain)
		}
	}
}

func TestNormalizeDomainRejectsNonPVALIDDecodedALabels(t *testing.T) {
	for _, domain := range []string{
		"xn--ab-1ca.example",
		"xn--ab-90t.example",
		"xn--ab-l13a.example",
		"xn--ab-fea.example",
		"xn--ab-0u72a.example",
		"xn--ab-jv72a.example",
		"xn--ab-z2t.example",
		"xn--ab-g5x.example",
	} {
		if _, err := NormalizeDomain(domain); err == nil {
			t.Errorf("NormalizeDomain(%q) accepted a non-PVALID decoded U-label", domain)
		}
	}
}
