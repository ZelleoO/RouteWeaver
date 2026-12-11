package transaction

import (
	"strings"
	"testing"
)

func TestLegacyHelperAbsenceMarkerRejectsMalformedAndMismatchedData(t *testing.T) {
	cli := strings.Repeat("a", 64)
	marker := LegacyHelperAbsenceMarker(cli)
	if err := ValidateLegacyHelperAbsenceMarker(marker, cli); err != nil { t.Fatal(err) }
	if err := ValidateLegacyHelperAbsenceMarker(marker, strings.Repeat("b", 64)); err == nil { t.Fatal("mismatched CLI digest accepted") }
	if err := ValidateLegacyHelperAbsenceMarker(append(marker, 'x'), cli); err == nil { t.Fatal("trailing data accepted") }
	if err := ValidateLegacyHelperAbsenceMarker(marker, strings.Repeat("0", 64)); err == nil { t.Fatal("zero digest accepted") }
}
