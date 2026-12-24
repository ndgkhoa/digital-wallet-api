package identity

import (
	"strings"
	"sync"

	_ "embed"
)

// Lists of commonly used secrets that NIST SP 800-63B-4 and OWASP ASVS 5.0 (6.2.4) ask to refuse.
var (
	//go:embed blocklist/common-passwords.txt
	commonPasswordList string
	//go:embed blocklist/common-pins.txt
	commonPINList string

	commonPasswords = sync.OnceValue(func() map[string]struct{} { return lines(commonPasswordList) })
	commonPINs      = sync.OnceValue(func() map[string]struct{} { return lines(commonPINList) })
)

// commonPassword compares the whole password, ignoring case, as the lists are lower-cased.
func commonPassword(password string) bool {
	_, ok := commonPasswords()[strings.ToLower(password)]
	return ok
}

func commonPIN(pin string) bool {
	_, ok := commonPINs()[pin]
	return ok
}

func lines(list string) map[string]struct{} {
	set := make(map[string]struct{})
	for line := range strings.Lines(list) {
		line = strings.TrimRight(line, "\r\n")
		if line != "" && !strings.HasPrefix(line, "#") {
			set[line] = struct{}{}
		}
	}
	return set
}
