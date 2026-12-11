package transaction

import (
	"strings"
	"testing"
)

func TestRollbackManifestStrictRoundTripAndValidation(t *testing.T) {
	m := RollbackManifest{
		SchemaVersion: RollbackManifestSchemaVersion,
		TransactionID: strings.Repeat("a", 32),
		PreviousCLISHA256: strings.Repeat("1", 64),
		PreviousHelperSHA256: strings.Repeat("0", 64),
		InstalledCLISHA256: strings.Repeat("2", 64),
		InstalledHelperSHA256: strings.Repeat("3", 64),
	}
	data, err := EncodeRollbackManifest(m)
	if err != nil { t.Fatal(err) }
	got, err := DecodeRollbackManifest(data)
	if err != nil { t.Fatal(err) }
	if got != m { t.Fatalf("round trip mismatch: %+v", got) }
	if _, err := DecodeRollbackManifest(append(data, []byte("{}")...)); err == nil { t.Fatal("trailing JSON accepted") }
	bad := strings.Replace(string(data), "schema_version", "unknown_field", 1)
	if _, err := DecodeRollbackManifest([]byte(bad)); err == nil { t.Fatal("unknown field accepted") }
	dup := strings.TrimSuffix(strings.TrimSpace(string(data)), "}") + ",\"schema_version\":1}"
	if _, err := DecodeRollbackManifest([]byte(dup)); err == nil { t.Fatal("duplicate field accepted") }
}
