package webhook

import "errors"

var (
	ErrEndpointNotFound = errors.New("webhook endpoint not found")
	ErrDeliveryNotFound = errors.New("webhook delivery not found")
	ErrInvalidURL       = errors.New("a webhook URL is an https URL of at most 2048 characters, without credentials")
	ErrTooManyEndpoints = errors.New("a merchant has at most 5 active webhook endpoints")
	// ErrBlockedAddress refuses an endpoint that resolves to our own or a private network.
	ErrBlockedAddress = errors.New("webhook endpoint resolves to a private, loopback or link-local address")
	// ErrNotDelivered is any answer but 2xx; the delivery is tried again.
	ErrNotDelivered = errors.New("webhook endpoint did not accept the delivery")
)
