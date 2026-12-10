package routing

import (
	"bufio"
	"fmt"
	"io"
	"net/netip"
	"strings"
	"unicode"

	"golang.org/x/net/idna"
)

// ReadEntries reads a line-oriented list. Blank lines and comments are ignored.
func ReadEntries(r io.Reader) ([]string, error) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 4096), 1024*1024)
	var entries []string
	for line := 1; scanner.Scan(); line++ {
		value := strings.TrimSpace(scanner.Text())
		if value == "" || strings.HasPrefix(value, "#") {
			continue
		}
		if strings.ContainsAny(value, " \t") {
			return nil, fmt.Errorf("line %d: whitespace inside entry %q", line, value)
		}
		entries = append(entries, value)
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read list: %w", err)
	}
	return entries, nil
}

func validateContextO(label string) error {
	runes := []rune(label)
	hasKatakanaMiddleDot := false
	hasJapaneseScript := false
	hasArabicIndic := false
	hasExtendedArabicIndic := false

	for i, character := range runes {
		switch character {
		case '\u00b7':
			if i == 0 || i == len(runes)-1 || runes[i-1] != 'l' || runes[i+1] != 'l' {
				return fmt.Errorf("U+00B7 must appear between two lowercase Latin l characters")
			}
		case '\u0375':
			if i == len(runes)-1 || !unicode.In(runes[i+1], unicode.Greek) {
				return fmt.Errorf("U+0375 must be followed by a Greek-script character")
			}
		case '\u05f3', '\u05f4':
			if i == 0 || !unicode.In(runes[i-1], unicode.Hebrew) {
				return fmt.Errorf("Hebrew punctuation must follow a Hebrew-script character")
			}
		case '\u30fb':
			hasKatakanaMiddleDot = true
		}

		if character != '\u30fb' &&
			(unicode.In(character, unicode.Han) || unicode.In(character, unicode.Hiragana) || unicode.In(character, unicode.Katakana)) {
			hasJapaneseScript = true
		}
		if character >= '\u0660' && character <= '\u0669' {
			hasArabicIndic = true
		}
		if character >= '\u06f0' && character <= '\u06f9' {
			hasExtendedArabicIndic = true
		}
	}
	if hasKatakanaMiddleDot && !hasJapaneseScript {
		return fmt.Errorf("U+30FB requires a Han, Hiragana or Katakana character in the label")
	}
	if hasArabicIndic && hasExtendedArabicIndic {
		return fmt.Errorf("Arabic-Indic and Extended Arabic-Indic digits cannot be mixed in one label")
	}
	return nil
}

func validateIDNAPValid(label string) error {
	for _, character := range label {
		if unicode.IsLetter(character) || unicode.IsMark(character) || unicode.IsDigit(character) {
			continue
		}
		switch character {
		case '-', '\u00b7', '\u0375', '\u05f3', '\u05f4', '\u30fb',
			'\u200c', '\u200d', '\u06fd', '\u06fe', '\u0f0b', '\u3007', '\u19da':
			continue
		default:
			return fmt.Errorf("disallowed IDNA codepoint U+%04X", character)
		}
	}
	return nil
}

func validateIDNALabels(value string) error {
	for _, label := range strings.Split(value, ".") {
		var unicodeLabel string
		var err error
		if strings.HasPrefix(label, "xn--") {
			// Decode the ACE payload without UTS #46 lookup mapping. Mapping first
			// can erase disallowed codepoints before strict registration checks.
			unicodeLabel, err = idna.Punycode.ToUnicode(label)
		} else {
			unicodeLabel, err = idna.Lookup.ToUnicode(label)
		}
		if err != nil {
			return fmt.Errorf("invalid IDNA label: %w", err)
		}
		if err := validateIDNAPValid(unicodeLabel); err != nil {
			return err
		}
		if err := validateContextO(unicodeLabel); err != nil {
			return err
		}
		if _, err := idna.Registration.ToASCII(unicodeLabel); err != nil {
			return fmt.Errorf("U-label violates IDNA2008 registration rules: %w", err)
		}
		if strings.HasPrefix(label, "xn--") {
			canonical, err := idna.Lookup.ToASCII(unicodeLabel)
			if err != nil || canonical != label {
				return fmt.Errorf("non-canonical A-label %q", label)
			}
		}
	}
	return nil
}

// NormalizeDomain accepts a plain DNS name, not a URL, wildcard, port or IP.
func NormalizeDomain(input string) (string, error) {
	value := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(input)), ".")
	if value == "" || strings.Contains(value, "://") || strings.ContainsAny(value, "/*:@[]") {
		return "", fmt.Errorf("invalid domain %q", input)
	}
	if _, err := netip.ParseAddr(value); err == nil {
		return "", fmt.Errorf("IP address %q is not a domain", input)
	}
	if err := validateIDNALabels(value); err != nil {
		return "", fmt.Errorf("invalid domain %q: %w", input, err)
	}
	ascii, err := idna.Lookup.ToASCII(value)
	if err != nil {
		return "", fmt.Errorf("invalid domain %q: %w", input, err)
	}
	value = strings.ToLower(ascii)
	if _, err := netip.ParseAddr(value); err == nil {
		return "", fmt.Errorf("IP address %q is not a domain", input)
	}
	if len(value) > 253 {
		return "", fmt.Errorf("domain is longer than 253 characters")
	}
	for _, label := range strings.Split(value, ".") {
		if len(label) >= 4 && label[2:4] == "--" && !strings.HasPrefix(label, "xn--") {
			return "", fmt.Errorf("invalid IDNA hyphen placement in %q", input)
		}
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return "", fmt.Errorf("invalid DNS label in %q", input)
		}
		for _, ch := range label {
			if !(ch >= 'a' && ch <= 'z') && !(ch >= '0' && ch <= '9') && ch != '-' {
				return "", fmt.Errorf("invalid character in domain %q", input)
			}
		}
	}
	return value, nil
}

// NormalizePrefix parses an IP address or CIDR and returns a masked prefix.
func NormalizePrefix(input string) (netip.Prefix, error) {
	value := strings.TrimSpace(input)
	if addr, err := netip.ParseAddr(value); err == nil {
		return netip.PrefixFrom(addr, addr.BitLen()), nil
	}
	prefix, err := netip.ParsePrefix(value)
	if err != nil {
		return netip.Prefix{}, fmt.Errorf("invalid IP/CIDR %q: %w", input, err)
	}
	return prefix.Masked(), nil
}
