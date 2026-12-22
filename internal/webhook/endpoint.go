// Package webhook tells merchants what happened to their payments: signed, retried and logged.
package webhook

import (
	"net/url"
	"time"

	"github.com/google/uuid"
)

const (
	// MaxEndpoints keeps a merchant from multiplying every delivery.
	MaxEndpoints = 5
	maxURL       = 2048
)

// EndpointStatus is whether an endpoint still receives deliveries.
type EndpointStatus string

const (
	Active   EndpointStatus = "active"
	Disabled EndpointStatus = "disabled"
)

// Endpoint is where a merchant receives events; its secret is shown once, when it is created.
type Endpoint struct {
	id         uuid.UUID
	merchantID uuid.UUID
	url        string
	status     EndpointStatus
	createdAt  time.Time
}

// newEndpoint accepts plain http only where the configuration allows it, for local runs.
func newEndpoint(id, merchantID uuid.UUID, raw string, allowHTTP bool, at time.Time) (Endpoint, error) {
	u, err := url.Parse(raw)
	if err != nil || len(raw) > maxURL || u.Host == "" || u.User != nil || u.Fragment != "" ||
		(u.Scheme != "https" && (u.Scheme != "http" || !allowHTTP)) {
		return Endpoint{}, ErrInvalidURL
	}
	return Endpoint{id: id, merchantID: merchantID, url: u.String(), status: Active, createdAt: at}, nil
}

func (e Endpoint) ID() uuid.UUID        { return e.id }
func (e Endpoint) URL() string          { return e.url }
func (e Endpoint) CreatedAt() time.Time { return e.createdAt }
