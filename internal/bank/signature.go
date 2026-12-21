// Package bank talks to the bank: payouts, status queries and the signatures on its callbacks.
package bank

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

const SignatureHeader = "Bank-Signature"

var ErrBadSignature = errors.New("bank signature is missing, malformed, stale or wrong")

// Sign makes the Bank-Signature value t=<unix>,v1=<hex HMAC-SHA256 of "t.body">, as Stripe does.
func Sign(secret []byte, at time.Time, body []byte) string {
	t := strconv.FormatInt(at.Unix(), 10)
	return "t=" + t + ",v1=" + hex.EncodeToString(mac(secret, t, body))
}

// VerifySignature rejects a callback outside the window, so a captured one cannot be replayed later.
func VerifySignature(secret []byte, header string, body []byte, now time.Time, window time.Duration) error {
	var t, v1 string
	for part := range strings.SplitSeq(header, ",") {
		key, value, _ := strings.Cut(part, "=")
		switch key {
		case "t":
			t = value
		case "v1":
			v1 = value
		}
	}
	unix, err := strconv.ParseInt(t, 10, 64)
	if err != nil {
		return fmt.Errorf("%w: timestamp", ErrBadSignature)
	}
	if age := now.Sub(time.Unix(unix, 0)); age > window || age < -window {
		return fmt.Errorf("%w: outside the %s window", ErrBadSignature, window)
	}
	got, err := hex.DecodeString(v1)
	if err != nil || !hmac.Equal(got, mac(secret, t, body)) {
		return fmt.Errorf("%w: digest", ErrBadSignature)
	}
	return nil
}

func mac(secret []byte, t string, body []byte) []byte {
	m := hmac.New(sha256.New, secret)
	m.Write([]byte(t + "."))
	m.Write(body)
	return m.Sum(nil)
}
