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


func TestParseDomainListStrictRemainsDefault(t *testing.T) {
	_, err := ParseDomainList(strings.NewReader("valid.example\nservice_name.example\n"))
	if err == nil || !strings.Contains(err.Error(), "line 2") {
		t.Fatalf("strict default should reject malformed line 2, got %v", err)
	}
}

func TestParseDomainListSkipInvalidWithBounds(t *testing.T) {
	input := "Example.org\nexample.org\nservice_name.example\ninvalid host.example\nпример.рф\n"
	got, err := ParseDomainListWithOptions(strings.NewReader(input), ParseOptions{
		InvalidEntries: "skip", MaxInvalidEntries: 2, MaxInvalidPercent: 40,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Stats.InputEntries != 5 || got.Stats.UniqueEntries != 2 ||
		got.Stats.Duplicates != 1 || got.Stats.RejectedEntries != 2 {
		t.Fatalf("unexpected parse stats: %+v", got.Stats)
	}
	if len(got.Domains) != 2 || got.Domains[0] != "example.org" || got.Domains[1] != "xn--e1afmkfd.xn--p1ai" {
		t.Fatalf("unexpected accepted domains: %#v", got.Domains)
	}
}

func TestParseDomainListSkipRejectsExceededCount(t *testing.T) {
	_, err := ParseDomainListWithOptions(strings.NewReader("good.example\nbad_name.example\n"), ParseOptions{
		InvalidEntries: "skip", MaxInvalidEntries: 0, MaxInvalidPercent: 1,
	})
	if err == nil || !strings.Contains(err.Error(), "requires max_invalid_entries") {
		t.Fatalf("expected invalid skip configuration rejection, got %v", err)
	}
	_, err = ParseDomainListWithOptions(strings.NewReader("good.example\nbad_name.example\n"), ParseOptions{
		InvalidEntries: "skip", MaxInvalidEntries: 1, MaxInvalidPercent: 1,
	})
	if err == nil || !strings.Contains(err.Error(), "exceeds max_invalid_percent") {
		t.Fatalf("expected invalid percentage limit rejection, got %v", err)
	}
	_, err = ParseDomainListWithOptions(strings.NewReader("good.example\n"), ParseOptions{
		InvalidEntries: "skip", MaxInvalidEntries: 1, MaxInvalidPercent: 1.01,
	})
	if err == nil || !strings.Contains(err.Error(), "requires max_invalid_entries") {
		t.Fatalf("expected percentages above one to be rejected, got %v", err)
	}
}

func TestParseDomainListSkipRejectsExceededAbsoluteLimit(t *testing.T) {
	_, err := ParseDomainListWithOptions(strings.NewReader("good.example\nbad_name.example\nbad$name.example\n"), ParseOptions{
		InvalidEntries: "skip", MaxInvalidEntries: 1, MaxInvalidPercent: 50,
	})
	if err == nil || !strings.Contains(err.Error(), "exceeds max_invalid_entries") {
		t.Fatalf("expected absolute invalid-entry limit rejection, got %v", err)
	}
}

func TestParseDomainListSkipRejectsAllInvalid(t *testing.T) {
	_, err := ParseDomainListWithOptions(strings.NewReader("bad_name.example\nbad$name.example\n"), ParseOptions{
		InvalidEntries: "skip", MaxInvalidEntries: 5, MaxInvalidPercent: 100,
	})
	if err == nil || !strings.Contains(err.Error(), "no valid domains") {
		t.Fatalf("expected empty accepted list rejection, got %v", err)
	}
}
