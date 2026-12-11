//go:build windows && !updater_e2e

package main

import "github.com/ZelleoO/RouteWeaver/internal/updater/transaction"

// afterTransactionJournalWrite is intentionally inert in production builds.
func afterTransactionJournalWrite(transaction.Journal) {}

// afterTransactionHelperRemoval is intentionally inert in production builds.
func afterTransactionHelperRemoval(transaction.Journal) {}
