// Package palette provides color palette generation using color theory harmony rules.
// It implements classical color harmony algorithms including monochromatic, complementary,
// analogous, triadic, tetradic, split-complementary, and square harmonies.
package palette

import (
	"time"

	"github.com/kyanite/prism/internal/color"
)

// Palette represents a color palette with metadata and harmony information.
// It contains a collection of colors generated from a base color using a specific harmony rule.
type Palette struct {
	ID          string        `json:"id"`
	Name        string        `json:"name"`
	Description string        `json:"description,omitempty"`
	Colors      []color.Color `json:"colors"`
	HarmonyRule string        `json:"harmony_rule"`
	BaseColor   color.Color   `json:"base_color"`
	CreatedAt   time.Time     `json:"created_at"`
	UpdatedAt   time.Time     `json:"updated_at"`
	Tags        []string      `json:"tags,omitempty"`
}

// HarmonyRule defines color harmony rules
type HarmonyRule string

const (
	// Monochromatic varies saturation and lightness of a single base hue.
	Monochromatic HarmonyRule = "monochromatic"
	// Complementary pairs opposing hues across the color wheel.
	Complementary HarmonyRule = "complementary"
	// Analogous selects neighboring hues on the color wheel.
	Analogous HarmonyRule = "analogous"
	// Triadic spaces three hues evenly around the color wheel.
	Triadic HarmonyRule = "triadic"
	// Tetradic forms two complementary hue pairs (rectangular harmony).
	Tetradic HarmonyRule = "tetradic"
	// SplitComplementary pairs a base hue with two hues adjacent to its complement.
	SplitComplementary HarmonyRule = "split_complementary"
	// Square spaces four hues at 90-degree intervals around the wheel.
	Square HarmonyRule = "square"
)

// AllRules returns all available harmony rules
func AllRules() []HarmonyRule {
	return []HarmonyRule{
		Monochromatic,
		Complementary,
		Analogous,
		Triadic,
		Tetradic,
		SplitComplementary,
		Square,
	}
}
