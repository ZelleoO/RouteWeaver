package threexui

import (
	"strings"
	"testing"
)

func TestParseLocalSettings(t *testing.T) {
	port, basePath, err := parseLocalSettings("port: 13852\nwebBasePath: /secret-panel/\n")
	if err != nil {
		t.Fatal(err)
	}
	if port != 13852 || basePath != "/secret-panel/" {
		t.Fatalf("unexpected discovery values: port=%d path=%q", port, basePath)
	}
}

func TestParseLocalSettingsRejectsInvalidOrConflictingValues(t *testing.T) {
	for _, input := range []string{
		"webBasePath: /panel\n",
		"port: 0\nwebBasePath: /panel\n",
		"port: 65536\nwebBasePath: /panel\n",
		"port: 13852\nport: 13853\nwebBasePath: /panel\n",
		"port: 13852\nwebBasePath: /../etc\n",
		"port: 13852\nwebBasePath: //outside/panel\n",
		"port: 13852\nwebBasePath: /panel?token=x\n",
		"port: 13852\nwebBasePath: /panel%2fadmin\n",
	} {
		if _, _, err := parseLocalSettings(input); err == nil {
			t.Errorf("unsafe settings were accepted: %q", input)
		}
	}
}

func TestNormalizeWebBasePath(t *testing.T) {
	cases := map[string]string{
		"": "/",
		"/": "/",
		"panel": "/panel/",
		"/panel/": "/panel/",
	}
	for input, want := range cases {
		got, err := normalizeWebBasePath(input)
		if err != nil || got != want {
			t.Errorf("normalizeWebBasePath(%q) = %q, %v; want %q", input, got, err, want)
		}
	}
}

func TestValidateLocalSettingsOutputBounded(t *testing.T) {
	if err := validateLocalSettingsOutput(strings.Repeat("x", (64<<10)+1)); err == nil {
		t.Fatal("oversized settings output was accepted")
	}
	if err := validateLocalSettingsOutput("port: 13852"); err != nil {
		t.Fatal(err)
	}
}
