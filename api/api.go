// Package api holds the OpenAPI description of the HTTP API. Tests check it against the
// golden response files and the real router, so it can't drift from the code.
package api

import _ "embed"

// Spec is openapi.yaml.
//
//go:embed openapi.yaml
var Spec []byte
