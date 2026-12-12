package randid

import (
	"encoding/hex"
	"testing"
)

func TestRandomHex(t *testing.T) {
	value := RandomHex(16)
	if len(value) != 32 {
		t.Fatalf("length = %d, want 32", len(value))
	}
	if _, err := hex.DecodeString(value); err != nil {
		t.Fatalf("not hex: %v", err)
	}
}

func TestUUIDv4(t *testing.T) {
	value := UUIDv4()
	if len(value) != 36 || value[14] != '4' {
		t.Fatalf("not a UUIDv4: %q", value)
	}
}
