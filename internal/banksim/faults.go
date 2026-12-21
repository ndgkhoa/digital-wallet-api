package banksim

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// FaultHeader carries the faults of one request, such as "delay=2s,error-after=503,duplicate-callback".
const FaultHeader = "Bank-Simulate"

// Faults are what a real bank does on a bad day, chosen per request by the caller.
type Faults struct {
	Delay             time.Duration // answer late
	ErrorBefore       int           // answer this status and do nothing
	ErrorAfter        int           // do the work, then answer this status, as when the reply is lost
	Reject            bool          // the payout fails at the bank
	DuplicateCallback bool          // send the callback twice
	LateCallback      time.Duration // send the callback this late
	WrongAmount       bool          // report 1 đồng more than was sent, for reconciliation
}

func ParseFaults(header string) (Faults, error) {
	var f Faults
	for item := range strings.SplitSeq(header, ",") {
		key, value, _ := strings.Cut(strings.TrimSpace(item), "=")
		var err error
		switch key {
		case "":
		case "delay":
			f.Delay, err = time.ParseDuration(value)
		case "error":
			f.ErrorBefore, err = strconv.Atoi(value)
		case "error-after":
			f.ErrorAfter, err = strconv.Atoi(value)
		case "reject":
			f.Reject = true
		case "duplicate-callback":
			f.DuplicateCallback = true
		case "late-callback":
			f.LateCallback, err = time.ParseDuration(value)
		case "wrong-amount":
			f.WrongAmount = true
		default:
			err = fmt.Errorf("unknown fault %q", key)
		}
		if err != nil {
			return Faults{}, fmt.Errorf("%s: %w", FaultHeader, err)
		}
	}
	return f, nil
}
