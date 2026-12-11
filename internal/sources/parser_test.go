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
	input := strings.Repeat("Example.org\n", 199) + "service_name.example\n"
	got, err := ParseDomainListWithOptions(strings.NewReader(input), ParseOptions{
		InvalidEntries: "skip", MaxInvalidEntries: 2, MaxInvalidPercent: 0.5,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Stats.InputEntries != 200 || got.Stats.UniqueEntries != 1 ||
		got.Stats.Duplicates != 198 || got.Stats.RejectedEntries != 1 {
		t.Fatalf("unexpected parse stats: %+v", got.Stats)
	}
	if len(got.Domains) != 1 || got.Domains[0] != "example.org" {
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
		InvalidEntries: "skip", MaxInvalidEntries: 1, MaxInvalidPercent: 1,
	})
	if err == nil || !strings.Contains(err.Error(), "exceeds max_invalid_entries") {
		t.Fatalf("expected absolute invalid-entry limit rejection, got %v", err)
	}
}

func TestParseDomainListSkipRejectsAllInvalid(t *testing.T) {
	_, err := ParseDomainListWithOptions(strings.NewReader("bad_name.example\nbad$name.example\n"), ParseOptions{
		InvalidEntries: "skip", MaxInvalidEntries: 5, MaxInvalidPercent: 1,
	})
	if err == nil || !strings.Contains(err.Error(), "exceeds max_invalid_percent") {
		t.Fatalf("expected all-invalid feed to exceed percentage limit, got %v", err)
	}
}


func TestParseDomainListRejectsUnicodeWhitespace(t *testing.T) {
	cases := map[string]string{
		"no-break space":    "\u00a0",
		"thin space":        "\u2009",
		"ideographic space": "\u3000",
		"file separator":    "\u001c",
		"group separator":    "\u001d",
		"record separator":   "\u001e",
		"unit separator":     "\u001f",
	}
	for name, whitespace := range cases {
		t.Run(name, func(t *testing.T) {
			input := strings.Repeat("valid.example\n", 200) + "bad" + whitespace + "name.example\n"
			if _, err := ParseDomainList(strings.NewReader("bad" + whitespace + "name.example\n")); err == nil ||
				!strings.Contains(err.Error(), "whitespace inside entry") {
				t.Fatalf("strict parser must reject embedded Unicode whitespace, got %v", err)
			}
			got, err := ParseDomainListWithOptions(strings.NewReader(input), ParseOptions{
				InvalidEntries: "skip", MaxInvalidEntries: 1, MaxInvalidPercent: 1,
			})
			if err != nil {
				t.Fatal(err)
			}
			if got.Stats.InputEntries != 201 || got.Stats.UniqueEntries != 1 ||
				got.Stats.Duplicates != 199 || got.Stats.RejectedEntries != 1 {
				t.Fatalf("Unicode whitespace was not rejected consistently: %+v", got.Stats)
			}
		})
	}
}

func TestParseIPAndMixedListsRejectUnicodeWhitespace(t *testing.T) {
	for name, parse := range map[string]func() error{
		"IP list": func() error {
			_, err := ParseIPList(strings.NewReader("192.0.2.1\n192.0.2.\u00a02\n"))
			return err
		},
		"mixed list": func() error {
			_, err := ParseMixedList(strings.NewReader("valid.example\nbad\u2009name.example\n"))
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			if err := parse(); err == nil || !strings.Contains(err.Error(), "whitespace inside entry") {
				t.Fatalf("parser must reject embedded Unicode whitespace, got %v", err)
			}
		})
	}
}
