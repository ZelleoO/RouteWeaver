//go:build linux

package releasefeed

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ZelleoO/RouteWeaver/internal/aggregate"
)

const fakeReleasePublisher = `#!/usr/bin/env python3
import json
import os
import shutil
import sys

args = sys.argv[1:]
with open(os.environ["GH_CALL_LOG"], "a", encoding="utf-8") as log:
    log.write(json.dumps(args) + "\\n")

if args[:2] == ["release", "create"]:
    tag = args[2]
    asset_dir = os.environ["FAKE_GH_ASSET_DIR"]
    for source in args[3:]:
        if source.startswith("--"):
            break
        shutil.copy2(source, os.path.join(asset_dir, os.path.basename(source)))
    with open(os.environ["FAKE_GH_TAG_FILE"], "w", encoding="utf-8") as output:
        output.write(tag)
    raise SystemExit(0)

if args and args[0] == "api":
    if "--method" in args and "PATCH" in args:
        raise SystemExit(0)
    if "--jq" in args:
        expression = args[args.index("--jq") + 1]
        if expression == ".id":
            print("42")
            raise SystemExit(0)
        if expression == ".draft == false and .make_latest == false":
            print("true")
            raise SystemExit(0)

raise SystemExit(2)
`

// This Linux-only integration test joins the real shell publisher and Go
// downloader with a deterministic fake GitHub CLI/API. It covers the complete
// synthetic build -> draft upload -> publish verification -> download -> verify
// lifecycle without creating a public Release or requiring network access.
func TestPublisherOutputCanBeDownloadedAndVerifiedEndToEnd(t *testing.T) {
	repositoryRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	projectRoot := t.TempDir()
	fixture := aggregate.Result{
		Domains: map[string][]string{
			"blocked-domains": {"blocked.fixture.example"},
		},
		Prefixes: map[string][]string{
			"blocked-ipv4": {"203.0.113.0/24"},
		},
		CanPublish: true,
	}
	written, err := aggregate.WriteArtifactsWithAssets(
		projectRoot,
		fixture,
		[]byte(`{"routing":{"rules":[]}}`),
		[]byte("synthetic-geosite"),
		[]byte("synthetic-geoip"),
	)
	if err != nil {
		t.Fatalf("build synthetic routing-data Release: %v", err)
	}
	releaseDirectory := filepath.Dir(written.ManifestPath)
	relativeReleaseDirectory, err := filepath.Rel(projectRoot, releaseDirectory)
	if err != nil {
		t.Fatal(err)
	}
	relativeReleaseDirectory = filepath.ToSlash(relativeReleaseDirectory)

	fakeRoot := t.TempDir()
	fakeBin := filepath.Join(fakeRoot, "bin")
	uploadedAssets := filepath.Join(fakeRoot, "uploaded-assets")
	if err := os.MkdirAll(fakeBin, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(uploadedAssets, 0o750); err != nil {
		t.Fatal(err)
	}
	fakeGH := filepath.Join(fakeBin, "gh")
	if err := os.WriteFile(fakeGH, []byte(fakeReleasePublisher), 0o750); err != nil {
		t.Fatal(err)
	}
	tagPath := filepath.Join(fakeRoot, "published-tag.txt")
	callLog := filepath.Join(fakeRoot, "gh-calls.jsonl")

	publisher := filepath.Join(repositoryRoot, "scripts", "publish_routing_data_release.sh")
	command := exec.Command("bash", publisher, relativeReleaseDirectory)
	command.Dir = projectRoot
	command.Env = append(os.Environ(),
		"PATH="+fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"GITHUB_REPOSITORY=acme/RouteWeaver",
		"GITHUB_RUN_ID=123456",
		"GITHUB_RUN_ATTEMPT=2",
		"GH_CALL_LOG="+callLog,
		"FAKE_GH_ASSET_DIR="+uploadedAssets,
		"FAKE_GH_TAG_FILE="+tagPath,
	)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("run routing-data Release publisher: %v\n%s", err, output)
	}

	tagBytes, err := os.ReadFile(tagPath)
	if err != nil {
		t.Fatalf("publisher did not create a Release tag: %v", err)
	}
	tag := string(tagBytes)
	if tag != "routing-data-123456-2" {
		t.Fatalf("publisher tag = %q, want routing-data-123456-2", tag)
	}

	assets := make(map[string][]byte)
	entries, err := os.ReadDir(uploadedAssets)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.IsDir() {
			t.Fatalf("publisher uploaded unexpected directory %q", entry.Name())
		}
		data, err := os.ReadFile(filepath.Join(uploadedAssets, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		assets[entry.Name()] = data
	}
	if len(assets) != len(requiredAssets)+len(optionalAssets) {
		t.Fatalf("publisher uploaded %d assets, want %d", len(assets), len(requiredAssets)+len(optionalAssets))
	}

	callBytes, err := os.ReadFile(callLog)
	if err != nil {
		t.Fatal(err)
	}
	var calls [][]string
	for _, line := range strings.Split(strings.TrimSpace(string(callBytes)), "\n") {
		var args []string
		if err := json.Unmarshal([]byte(line), &args); err != nil {
			t.Fatal(err)
		}
		calls = append(calls, args)
	}
	if len(calls) != 4 {
		t.Fatalf("publisher made %d gh calls, want 4: %s", len(calls), callBytes)
	}
	if !containsArgument(calls[0], "--draft") || !containsArgument(calls[0], "--latest=false") {
		t.Fatalf("publisher did not create a non-latest draft Release: %v", calls[0])
	}
	if !containsArgument(calls[2], "PATCH") || !containsArgument(calls[2], "draft=false") || !containsArgument(calls[2], "make_latest=false") {
		t.Fatalf("publisher did not publish with make_latest=false: %v", calls[2])
	}

	apiBody, err := json.Marshal([]Release{releaseWithAssets("acme/RouteWeaver", tag, assets)})
	if err != nil {
		t.Fatal(err)
	}
	clientRoot := t.TempDir()
	result, err := downloadLatest(context.Background(), "acme/RouteWeaver", clientRoot, testClient(apiBody, assets))
	if err != nil {
		t.Fatalf("download published synthetic routing-data Release: %v", err)
	}
	if result.Tag != tag {
		t.Fatalf("downloader selected tag %q, want %q", result.Tag, tag)
	}
	if result.Files != len(assets) {
		t.Fatalf("downloader installed %d files, want %d", result.Files, len(assets))
	}
	if err := aggregate.VerifyLatest(clientRoot); err != nil {
		t.Fatalf("downloaded publisher output did not pass independent verification: %v", err)
	}
	var latest aggregate.LatestArtifact
	latestBytes, err := os.ReadFile(filepath.Join(clientRoot, "build", "latest.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(latestBytes, &latest); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(latest.ReleaseDir, result.BundleSHA256) {
		t.Fatalf("latest pointer %q does not identify downloaded bundle %s", latest.ReleaseDir, result.BundleSHA256)
	}
	if output == nil {
		t.Fatal(fmt.Errorf("publisher output was unexpectedly nil"))
	}
}

func containsArgument(args []string, expected string) bool {
	for _, value := range args {
		if value == expected {
			return true
		}
	}
	return false
}
