package export

import (
	"encoding/json"

	"github.com/kyanite/prism/internal/palette"
)

// JSON exports palette to JSON format
func JSON(p palette.Palette) ([]byte, error) {
	// Format matches PRD specification (RFC 8259 compliant)
	return json.MarshalIndent(p, "", "  ")
}

// JSONCompact exports palette to compact JSON
func JSONCompact(p palette.Palette) ([]byte, error) {
	return json.Marshal(p)
}
