//go:build windows && updater_e2e

package main

import (
	"os"

	"github.com/ZelleoO/RouteWeaver/internal/updater/transaction"
)

// afterTransactionJournalWrite exists only in explicitly tagged E2E binaries.
// It terminates the helper after a durable, verified journal replacement.
func afterTransactionJournalWrite(j transaction.Journal) {
	phaseKey := string(j.Phase)
	if j.PendingOperation != "" {
		phaseKey += ":" + j.PendingOperation
	}
	if os.Getenv("ROUTEWEAVER_TEST_CRASH_PHASE") == phaseKey {
		os.Exit(86)
	}
}
