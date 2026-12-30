package units

import "slices"

// Basic lists the units a product's default unit is one of: what a person
// picks when buying it or writing down what is at home.
var Basic = []string{"kg", "g", "l", "ml", "pcs"}

// IsBasic reports whether code is one of the Basic units.
func IsBasic(code string) bool { return slices.Contains(Basic, code) }

// smallNumber is the line between a number meant in kilograms or litres and one
// that is clearly in grams or millilitres: «фарш 2» is kilograms, «фарш 500»
// grams.
const smallNumber = 50

// Smaller and larger unit of one measure.
var (
	smaller = map[string]string{"kg": "g", "l": "ml"}
	large   = map[string]bool{"kg": true, "l": true}
)

// BareUnit is the unit of a number typed without one. catalogue is the
// product's unit in the dictionary, household the one this household last used
// ("" when none); the household's wins. A big number of a kilogram or litre
// product is in grams or millilitres. A small number is never read as grams or
// millilitres of a product sold by the kilogram, the litre or the piece, even
// when the household last wrote grams («фарш 500», then «фарш 2»), and a big
// one is never a count of pieces of a product sold by weight or volume. It is
// "" when neither unit is known.
func BareUnit(qty float64, catalogue, household string) string {
	unit := household
	if unit == "" {
		unit = catalogue
	}
	if large[unit] && qty >= smallNumber {
		return smaller[unit]
	}
	if (unit == "g" || unit == "ml") && (large[catalogue] || catalogue == "pcs") && qty < smallNumber {
		return catalogue
	}
	if unit == "pcs" && catalogue != "pcs" && catalogue != "" && qty >= smallNumber {
		if large[catalogue] {
			return smaller[catalogue]
		}
		return catalogue
	}
	return unit
}
