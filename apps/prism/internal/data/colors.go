// Package data embeds static color reference datasets used by prism.
package data

import _ "embed"

// ColorsJSON contains the embedded named-color catalog JSON bytes.
//
//go:embed colors.json
var ColorsJSON []byte
