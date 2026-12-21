package transfer

import "crypto/sha256"

func Fingerprint(c SendCommand) [sha256.Size]byte { return c.fingerprint() }
