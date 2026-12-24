// Package api holds the OpenAPI document that the server is generated from and checks requests against.
package api

import (
	"fmt"

	"github.com/getkin/kin-openapi/openapi3"

	_ "embed"
)

//go:embed openapi.yaml
var document []byte

// Spec parses the embedded document, kept as plain YAML rather than generated gzip and base64.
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
