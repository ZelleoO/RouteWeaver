package sources

import (
	"strings"
	"testing"
)

func TestParseDomainListNormalizesAndDeduplicates(t *testing.T) {
	got, err := ParseDomainList(strings.NewReader("# comment\nExample.COM.\nexample.com\nsub.example.com\n"))
	if err != nil { t.Fatal(err) }
	if got.Stats.InputEntries != 3 || got.Stats.UniqueEntries != 2 || got.Stats.Duplicates != 1 {
		t.Fatalf("unexpected stats: %+v", got.Stats)
	}
	if got.Domains[0] != "example.com" || got.Domains[1] != "sub.example.com" {
		t.Fatalf("unexpected domains: %#v", got.Domains)
	}
}

func TestParseIPListMasksAndDeduplicates(t *testing.T) {
	got, err := ParseIPList(strings.NewReader("192.0.2.1/24\n192.0.2.0/24\n2001:db8::1\n"))
	if err != nil { t.Fatal(err) }
	if got.Stats.UniqueEntries != 2 || got.Stats.Duplicates != 1 { t.Fatalf("unexpected stats: %+v", got.Stats) }
	if got.Prefixes[0].String() != "192.0.2.0/24" { t.Fatalf("unexpected prefix: %s", got.Prefixes[0]) }
}

func TestParseMixedList(t *testing.T) {
	got, err := ParseMixedList(strings.NewReader("# feed\nexample.com\n192.0.2.1\nexample.com\n"))
	if err != nil { t.Fatal(err) }
	if len(got.Domains) != 1 || len(got.Prefixes) != 1 || got.Stats.Duplicates != 1 {
		t.Fatalf("unexpected parsed list: %+v", got)
	}
}

func TestParseDomainListReportsOriginalLine(t *testing.T) {
	_, err := ParseDomainList(strings.NewReader("# comment\n\nhttps://bad.example/path\n"))
	if err == nil || !strings.Contains(err.Error(), "line 3") {
		t.Fatalf("expected original line number 3, got %v", err)
	}
}
