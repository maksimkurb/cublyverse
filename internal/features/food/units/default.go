package units

import "slices"

// Basic lists the units a product's default unit is one of: what a person
// picks when buying it or writing down what is at home.
var Basic = []string{"kg", "g", "l", "ml", "pcs"}

// IsBasic reports whether code is one of the Basic units.
func IsBasic(code string) bool { return slices.Contains(Basic, code) }

// Lines between a number meant in one unit and in another. A number from
// smallNumber on is clearly grams or millilitres of a product sold by the
// kilogram or litre («фарш 500»); a number below packNumber of a product sold
// by the gram or millilitre counts packs («сметана 2»).
const (
	smallNumber = 50
	packNumber  = 10
)

// Smaller and larger unit of one measure.
var (
	smaller = map[string]string{"kg": "g", "l": "ml"}
	large   = map[string]bool{"kg": true, "l": true}
	little  = map[string]bool{"g": true, "ml": true}
)

// BareUnit is the unit of a number typed without one. catalogue is the
// product's unit in the dictionary, household the one this household last used
// ("" when none); the household's wins, except where the size of the number
// rules it out:
//
//   - kg and l: from 50 on the number is grams or millilitres;
//   - g and ml: below 10 it counts packs (pcs); a kilogram or litre product
//     stays in kilograms or litres below 50 and a counted one in pieces;
//   - pcs on a product sold by weight or volume: from 10 on a g or ml product
//     takes grams or millilitres, and from 50 on a kg or l one does too.
//
// It is "" when neither unit is known.
func BareUnit(qty float64, catalogue, household string) string {
	unit := household
	if unit == "" {
		unit = catalogue
	}
	switch {
	case large[unit] && qty >= smallNumber:
		return smaller[unit]
	case little[unit] && large[catalogue] && qty < smallNumber:
		return catalogue
	case little[unit] && catalogue == "pcs" && qty < smallNumber:
		return catalogue
	case little[unit] && qty < packNumber:
		return "pcs"
	case unit == "pcs" && large[catalogue] && qty >= smallNumber:
		return smaller[catalogue]
	case unit == "pcs" && little[catalogue] && qty >= packNumber:
		return catalogue
	}
	return unit
}

// ShopUnit is the key of food_ingredients.unit_grams holding the weight of one
// «шт» as the product is bought and kept at home, where that is not the piece a
// recipe counts: a head of garlic, not a clove. Recipes never read it.
const ShopUnit = "shop"

// packUnits are the unit_grams keys that weigh one bought pack.
var packUnits = []string{"pack", "box", "can", "bottle", "packet"}

// ShopPieceGrams is the weight of one «шт» in the shopping list and «Дома»; 0
// when it is unknown. measure is the dictionary's default unit of the product,
// "" when it has none. A «шт» of a product sold by the gram or millilitre is a
// pack, so its recipe piece (a nut, a slice) does not weigh it.
func ShopPieceGrams(measure string, pieceGrams float64, unitGrams map[string]float64) float64 {
	if g := unitGrams[ShopUnit]; g > 0 {
		return g
	}
	switch measure {
	case "pcs":
		if pieceGrams > 0 {
			return pieceGrams
		}
		return unitGrams["can"]
	case "g", "ml", "l":
		for _, u := range packUnits {
			if g := unitGrams[u]; g > 0 {
				return g
			}
		}
		return 0
	}
	return pieceGrams
}
