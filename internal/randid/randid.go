package randid

import (
	"crypto/rand"
	"encoding/hex"
	"strings"

	"github.com/google/uuid"
)

// RandomHex returns n random bytes hex-encoded (2n characters). On the very
// unlikely rand failure it returns zeroes so callers still get a stable shape.
func RandomHex(n int) string {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return strings.Repeat("0", n*2)
	}
	return hex.EncodeToString(buf)
}

// UUIDv4 returns a random UUID v4 string using the project's UUID library.
func UUIDv4() string { return uuid.NewString() }
