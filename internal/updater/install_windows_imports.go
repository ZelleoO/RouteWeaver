//go:build windows

package updater

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strings"
)
