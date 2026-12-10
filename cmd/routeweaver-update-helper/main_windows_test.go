//go:build windows

package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestWriteFailureResultUsesOnlyDerivedTargetPath(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "routeweaver.exe")
	resultPath := target + ".update-result.json"
	args := []string{
		"install",
		"not-a-pid",
		target,
		filepath.Join(dir, "staged.exe"),
		target + ".previous",
		resultPath,
		target + ".update-ready",
		"invalid-digest",
	}

	writeFailureResult(args, errors.New("invalid parent process ID"))

	data, err := os.ReadFile(resultPath)
	if err != nil {
		t.Fatalf("expected a result at the derived target path: %v", err)
	}
	var got result
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("decode result: %v", err)
	}
	if got.Status != "error" || got.Action != "install" || got.Error != "invalid parent process ID" {
		t.Fatalf("unexpected result: %+v", got)
	}
}

func TestWriteFailureResultRejectsCallerChosenPath(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "routeweaver.exe")
	arbitrary := filepath.Join(dir, "arbitrary-output.json")
	args := []string{
		"install",
		"not-a-pid",
		target,
		filepath.Join(dir, "staged.exe"),
		target + ".previous",
		arbitrary,
		target + ".update-ready",
		"invalid-digest",
	}

	writeFailureResult(args, errors.New("invalid parent process ID"))

	if _, err := os.Lstat(arbitrary); !os.IsNotExist(err) {
		t.Fatalf("helper wrote to caller-chosen path: %v", err)
	}
}

func TestWriteFailureResultIgnoresInvalidProtocol(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "routeweaver.exe")
	resultPath := target + ".update-result.json"

	writeFailureResult([]string{"unknown", "1", target, "stage", target + ".previous", resultPath, "ready", "digest"}, errors.New("failure"))
	writeFailureResult([]string{"install", "1"}, errors.New("failure"))
	if _, err := os.Lstat(resultPath); !os.IsNotExist(err) {
		t.Fatalf("helper wrote a result for an invalid protocol: %v", err)
	}
}
