package shopping

import (
	"math"
	"strings"
)

// Egg subproduct roles: a recipe that asks for yolks or whites is bought as
// whole eggs.
const (
	EggRoleYolk  = "yolk"
	EggRoleWhite = "white"
)

// EggSubproduct reports whether a product name means egg yolk or egg white.
// It is deliberately narrow: a word starting with "желт" or "белк" only counts
// next to an egg word ("яичн", "яиц", "яйц", "курин"), so "капуста
// белокочанная" or "белковый крем" stay ordinary products.
func EggSubproduct(name string) (string, bool) {
	yolk, white, egg := false, false, false
	for _, token := range strings.Fields(NormalizeName(name)) {
		token = strings.Trim(token, "-.,()[]«»\"'")
		switch {
		case strings.HasPrefix(token, "желт"):
			yolk = true
		case strings.HasPrefix(token, "бел"):
			white = true
		case strings.HasPrefix(token, "яич"), strings.HasPrefix(token, "яиц"),
			strings.HasPrefix(token, "яйц"), strings.HasPrefix(token, "курин"):
			egg = true
		}
	}
	if !egg {
		return "", false
	}
	switch {
	case yolk && !white:
		return EggRoleYolk, true
	case white && !yolk:
		return EggRoleWhite, true
	default:
		return "", false
	}
}

// MergeEggNeeds turns egg-subproduct needs into whole eggs before a recipe plan
// is materialized into the shopping list. A yolk and a white of the same egg
// are bought once: the egg count is whole eggs plus the larger of the yolks and
// the whites, rounded up. Every need of the egg product itself is folded in
// too, so one product line remains in pieces. Unconvertible units stay as they
// are. Without any egg need the input is returned unchanged.
func MergeEggNeeds(needed []Needed, products map[string]Product, eggKey string, eggProduct Product) []Needed {
	var out []Needed
	var whole, yolks, whites float64
	noQty := false
	changed := false
	for _, n := range needed {
		p := products[n.ProductKey]
		name := p.Name
		if name == "" {
			name = strings.TrimPrefix(n.ProductKey, "name:")
		}
		if n.ProductKey == eggKey {
			changed = true
			if n.Qty == nil {
				noQty = true
				continue
			}
			if count, ok := eggCount(eggProduct, *n.Qty, n.Unit); ok {
				whole += count
				continue
			}
			out = append(out, n)
			continue
		}
		role, ok := EggSubproduct(name)
		if !ok {
			out = append(out, n)
			continue
		}
		changed = true
		if n.Qty == nil {
			noQty = true
			continue
		}
		count, ok := eggCount(p, *n.Qty, n.Unit)
		if !ok {
			// An unknown unit is kept rather than silently dropped.
			out = append(out, n)
			continue
		}
		if role == EggRoleYolk {
			yolks += count
		} else {
			whites += count
		}
	}
	if !changed {
		return needed
	}
	total := whole
	if yolks > whites {
		total += yolks
	} else {
		total += whites
	}
	if total = math.Ceil(total - epsilon); total > 0 {
		qty := total
		out = append(out, Needed{
			ProductKey: eggKey, Name: eggProduct.Name, Aisle: eggProduct.Aisle,
			Qty: &qty, Unit: "",
		})
	}
	if noQty {
		out = append(out, Needed{
			ProductKey: eggKey, Name: eggProduct.Name, Aisle: eggProduct.Aisle, NoQty: true,
		})
	}
	return out
}

// eggCount converts a quantity of a product to whole-egg equivalents: a bare
// count is already eggs, a weight is divided by the piece weight of the
// product the recipe named.
func eggCount(p Product, qty float64, unit string) (float64, bool) {
	if canonUnit(unit) == "pcs" {
		return qty, true
	}
	if p.PieceGrams <= 0 {
		return 0, false
	}
	g, ok := grams(p, qty, unit)
	if !ok {
		return 0, false
	}
	return g / p.PieceGrams, true
}
