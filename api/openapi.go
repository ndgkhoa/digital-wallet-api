// Package api holds the OpenAPI document the server is generated from.
package api

import (
	"fmt"

	"github.com/getkin/kin-openapi/openapi3"

	_ "embed"
)

//go:embed openapi.yaml
var document []byte

// Spec parses the embedded document, kept as YAML rather than gzip and base64.
func Spec() (*openapi3.T, error) {
	return load(document)
}

func load(data []byte) (*openapi3.T, error) {
	loader := openapi3.NewLoader()
	spec, err := loader.LoadFromData(data)
	if err != nil {
		return nil, fmt.Errorf("load OpenAPI document: %w", err)
	}
	if err := spec.Validate(loader.Context); err != nil {
		return nil, fmt.Errorf("validate OpenAPI document: %w", err)
	}
	return spec, nil
}
