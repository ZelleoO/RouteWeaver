//go:build windows

package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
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

	writeFailureResultInDirectory(args, errors.New("invalid parent process ID"), dir)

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

	writeFailureResultInDirectory(args, errors.New("invalid parent process ID"), dir)

	if _, err := os.Lstat(arbitrary); !os.IsNotExist(err) {
		t.Fatalf("helper wrote to caller-chosen path: %v", err)
	}
}

func TestWriteFailureResultRejectsTargetOutsideHelperDirectory(t *testing.T) {
	helperDir := t.TempDir()
	targetDir := t.TempDir()
	target := filepath.Join(targetDir, "routeweaver.exe")
	resultPath := target + ".update-result.json"
	args := []string{
		"install",
		"not-a-pid",
		target,
		filepath.Join(targetDir, "staged.exe"),
		target + ".previous",
		resultPath,
		target + ".update-ready",
		"invalid-digest",
	}

	writeFailureResultInDirectory(args, errors.New("invalid parent process ID"), helperDir)

	if _, err := os.Lstat(resultPath); !os.IsNotExist(err) {
		t.Fatalf("helper wrote outside its executable directory: %v", err)
	}
}

func TestWriteFailureResultIgnoresInvalidProtocol(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "routeweaver.exe")
	resultPath := target + ".update-result.json"

	writeFailureResultInDirectory([]string{"unknown", "1", target, "stage", target + ".previous", resultPath, "ready", "digest"}, errors.New("failure"), dir)
	writeFailureResultInDirectory([]string{"install", "1"}, errors.New("failure"), dir)
	if _, err := os.Lstat(resultPath); !os.IsNotExist(err) {
		t.Fatalf("helper wrote a result for an invalid protocol: %v", err)
	}
}

func TestRunRejectsTargetOutsideHelperDirectory(t *testing.T) {
	targetDir := t.TempDir()
	target := filepath.Join(targetDir, "routeweaver.exe")
	args := []string{
		"install",
		"1",
		target,
		filepath.Join(targetDir, "staged.exe"),
		target + ".previous",
		target + ".update-result.json",
		target + ".update-ready",
		strings.Repeat("0", 64),
	}

	err := run(args)
	if err == nil || !strings.Contains(err.Error(), "helper executable directory") {
		t.Fatalf("expected helper to reject a target outside its directory, got %v", err)
	}
}


func TestValidateRegularFileRejectsReparsePoint(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target.exe")
	if err := os.WriteFile(target, []byte("valid executable"), 0o700); err != nil { t.Fatal(err) }
	link := filepath.Join(dir, "linked.exe")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("creating a Windows symlink requires privileges or Developer Mode: %v", err)
	}
	if err := validateRegularFile(link, false); err == nil {
		t.Fatal("expected a reparse-point executable to be rejected")
	}
	if err := validateRegularFile(target, false); err != nil {
		t.Fatalf("ordinary regular executable should be accepted: %v", err)
	}
}
