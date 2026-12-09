//go:build windows

// This test-only parent executable remains the running image while it starts the
// updater helper. It verifies replacement of an executable that is actually locked
// by the Windows loader, not merely replacement of a regular data file.
package main

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"time"
)

var version = "old"

func main() {
	if len(os.Args) == 2 && os.Args[1] == "--version" {
		fmt.Println(version)
		return
	}
	if len(os.Args) != 10 {
		fmt.Fprintln(os.Stderr, "invalid updater E2E parent arguments")
		os.Exit(2)
	}
	helperPath, action := os.Args[1], os.Args[2]
	target, staged, backup := os.Args[3], os.Args[4], os.Args[5]
	resultPath, readyPath, digest, pidFile := os.Args[6], os.Args[7], os.Args[8], os.Args[9]
	command := exec.Command(helperPath, action, strconv.Itoa(os.Getpid()), target, staged, backup, resultPath, readyPath, digest)
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	if err := command.Start(); err != nil {
		fmt.Fprintln(os.Stderr, "start updater helper:", err)
		os.Exit(1)
	}
	if err := command.Process.Release(); err != nil {
		fmt.Fprintln(os.Stderr, "release updater helper:", err)
		os.Exit(1)
	}
	if err := os.WriteFile(pidFile, []byte(strconv.Itoa(command.Process.Pid)), 0o600); err != nil {
		fmt.Fprintln(os.Stderr, "write updater helper PID:", err)
		os.Exit(1)
	}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(readyPath); err == nil {
			return
		}
		if _, err := os.Stat(resultPath); err == nil {
			fmt.Fprintln(os.Stderr, "updater helper failed before readiness; inspect result file")
			os.Exit(1)
		}
		time.Sleep(25 * time.Millisecond)
	}
	fmt.Fprintln(os.Stderr, "updater helper did not acquire the parent process handle")
	os.Exit(1)
}
