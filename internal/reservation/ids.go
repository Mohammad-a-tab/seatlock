package reservation

import (
	"crypto/rand"
	"encoding/hex"
)

// newID generates a random 16-byte hex-encoded identifier. Deliberately
// stdlib-only (crypto/rand + encoding/hex) rather than pulling in a UUID
// library, to keep the module's dependency footprint minimal for the
// phases that don't need a database yet.
func newID(prefix string) string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		// crypto/rand.Read failing is effectively unrecoverable (means the
		// OS's CSPRNG is broken); panicking here is preferable to silently
		// handing out a predictable/empty ID for something as sensitive as
		// an order or idempotency key.
		panic("reservation: failed to generate random ID: " + err.Error())
	}
	return prefix + "_" + hex.EncodeToString(b)
}
