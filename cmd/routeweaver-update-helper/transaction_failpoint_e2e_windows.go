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

// afterTransactionHelperRemoval terminates the E2E helper after the verified
// current helper has been removed but before the durable phase advances.
func afterTransactionHelperRemoval(j transaction.Journal) {
	phaseKey := string(j.Phase)
	if j.PendingOperation != "" {
		phaseKey += ":" + j.PendingOperation
	}
	phaseKey += ":removed"
	if os.Getenv("ROUTEWEAVER_TEST_CRASH_PHASE") == phaseKey {
		os.Exit(87)
	}
}
