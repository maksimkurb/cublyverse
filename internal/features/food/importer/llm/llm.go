// Package llm holds the JSON Schema the dictionary resolver (F2-10,
// docs/food/DESIGN.md §3 "Разбор ингредиентов") asks the model with, and
// the strict in-memory validation of its answer. Either a mapping to an
// approved ingredient or a new draft ingredient comes back per unmatched
// name; anything the schema does not allow discards the whole answer and
// writes nothing.
package llm

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"unicode"

	"github.com/google/uuid"

	"github.com/maksimkurb/cublyverse/internal/features/food/agent"
	"github.com/maksimkurb/cublyverse/internal/features/food/seed"
	"github.com/maksimkurb/cublyverse/internal/searchtext"
)

// Schema is the JSON Schema of the resolver answer. It travels in the
// prompt; the authoritative check is Validate in Go.
const Schema = `{
  "$schema": "https://json-schema.org/draft/2020-12/schema",
  "type": "object",
  "properties": {
    "decisions": {
      "type": "array",
      "items": {
        "type": "object",
        "properties": {
          "name": {"type": "string", "description": "One unmatched name from the request, verbatim"},
          "ingredient_id": {"type": "string", "description": "Id of an approved ingredient the name means; exactly one of ingredient_id and new_ingredient"},
          "new_ingredient": {
            "type": "object",
            "properties": {
              "name": {"type": "string", "description": "Canonical name of the new ingredient"},
              "synonyms": {"type": "array", "items": {"type": "string"}, "description": "Other names, the unmatched wording first"},
              "aisle": {"type": "string", "description": "One of the aisle codes from the request"},
              "protein_kind": {"type": "string", "description": "One of chicken, turkey, duck, goose, beef, pork, lamb, rabbit, game, fish, legume, dairy, egg, none"},
              "staple": {"type": "boolean"},
              "spicy": {"type": "boolean"},
              "allergens": {"type": "array", "items": {"type": "string"}, "description": "Any of gluten, crustaceans, eggs, fish, peanuts, soy, milk, nuts, celery, mustard, sesame, sulphites, lupin, molluscs"},
              "piece_grams": {"type": "number", "description": "Grams of one piece, when the ingredient is counted"},
              "ml_grams": {"type": "number", "description": "Grams in 1 ml, for spoons, glasses and liquids"},
              "default_shelf_days": {"type": "number", "description": "Whole days an at-home row keeps, when known"}
            },
            "required": ["name", "aisle"],
            "additionalProperties": false
          }
        },
        "required": ["name"],
        "additionalProperties": false
      }
    }
  },
  "required": ["decisions"],
  "additionalProperties": false
}`

// Name is one unresolved ingredient name sent to the model: the normalized
// form the catalogue counts, an example raw line and how often it was seen.
type Name struct {
	RawNorm string
	Example string
	Seen    int64
}

// Ingredient is one approved reference ingredient the model may map a name
// to.
type Ingredient struct {
	ID       string
	Name     string
	Synonyms []string
}

// Request builds the chat completion call for the names: the dictionary and
// the unmatched names with the answer schema. The model is the configured
// enrich one (FOOD_ENRICH_MODEL), like the step markup of F2-7.
func Request(names []Name, ingredients []Ingredient) agent.ChatRequest {
	var unmatched, dict strings.Builder
	for _, n := range names {
		fmt.Fprintf(&unmatched, "- %s (for example %q, seen %d)\n", n.RawNorm, n.Example, n.Seen)
	}
	for _, in := range ingredients {
		syn := strings.Join(in.Synonyms, ", ")
		if syn != "" {
			syn = " [" + syn + "]"
		}
		fmt.Fprintf(&dict, "- %s: %s%s\n", in.ID, in.Name, syn)
	}
	temp := 0.0
	return agent.ChatRequest{
		Model:    "",
		JSONMode: true,
		Messages: []agent.Message{
			{Role: "system", Content: "You map misspelled Russian ingredient names to a product dictionary. Answer with a single JSON object only."},
			{Role: "user", Content: "Approved ingredients (id: name [synonyms]):\n" + dict.String() +
				"\nUnmatched names (normalized name, example raw line, seen count):\n" + unmatched.String() +
				"\nFor every unmatched name return one decision: either {\"name\", \"ingredient_id\"} when it means an approved ingredient (a synonym to remember), or {\"name\", \"new_ingredient\"} when it is a product the dictionary lacks. " +
				"A new ingredient needs a canonical Russian name, the aisle code it belongs to (one of produce, dairy, meat_fish, grocery, bread, frozen, other) and, when clear, its kind, flags, allergens and weights. " +
				"Answer schema:\n" + Schema},
		},
		Temperature: &temp,
	}
}

// NewIngredient is one proposed reference ingredient before validation.
type NewIngredient struct {
	Name             string   `json:"name"`
	Synonyms         []string `json:"synonyms"`
	Aisle            string   `json:"aisle"`
	ProteinKind      string   `json:"protein_kind"`
	Staple           bool     `json:"staple"`
	Spicy            bool     `json:"spicy"`
	Allergens        []string `json:"allergens"`
	PieceGrams       *float64 `json:"piece_grams"`
	MlGrams          *float64 `json:"ml_grams"`
	DefaultShelfDays *float64 `json:"default_shelf_days"`
}

// rawDecision is one answer entry before validation.
type rawDecision struct {
	Name          string         `json:"name"`
	IngredientID  string         `json:"ingredient_id"`
	NewIngredient *NewIngredient `json:"new_ingredient"`
}

// Answer is the decoded model answer: one decision per unmatched name.
type Answer struct {
	Decisions []rawDecision `json:"decisions"`
}

// Parse decodes the chat content: it must be one JSON object matching the
// schema, with no unknown fields.
func Parse(content string) (Answer, error) {
	var out Answer
	dec := json.NewDecoder(strings.NewReader(content))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&out); err != nil {
		return Answer{}, fmt.Errorf("food resolve: answer is not a resolve object")
	}
	return out, nil
}

// Mapping sends an unmatched name to an approved ingredient as a synonym to
// remember.
type Mapping struct {
	Name         string
	IngredientID string
}

// Draft is a validated new reference ingredient, stored with draft status
// until the owner approves it.
type Draft struct {
	// For is the unmatched name the draft resolves.
	For              string
	Name             string
	Synonyms         []string
	Aisle            string
	ProteinKind      string
	Staple, Spicy    bool
	Allergens        []string
	PieceGrams       *float64
	MlGrams          *float64
	DefaultShelfDays *int32
}

// Scope is what an answer is validated against: the names the request sent,
// the approved ingredient ids it listed, every name or synonym the
// dictionary already holds (any status) and the aisle codes.
type Scope struct {
	// Sent holds the normalized names the model was asked about.
	Sent map[string]bool
	// Approved holds the approved ingredient ids the model may map to.
	Approved map[string]bool
	// Taken holds the normalized names and synonyms the dictionary already
	// holds, in any status: a draft must not collide with them.
	Taken map[string]bool
	// Aisles holds the aisle codes a draft may name.
	Aisles map[string]bool
}

// Plan is a fully validated answer, ready to write in one transaction.
type Plan struct {
	Mappings []Mapping
	Drafts   []Draft
}

// normName folds a name like the matcher does (lower case, «ё» as «е»,
// punctuation to spaces), so collisions are caught in the matching form.
func normName(s string) string {
	f := searchtext.Fold(s)
	var b strings.Builder
	b.Grow(len(f))
	space := true
	for _, r := range f {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			space = false
		} else if !space {
			b.WriteByte(' ')
			space = true
		}
	}
	return strings.TrimSuffix(b.String(), " ")
}

// Validate checks the decoded answer against the scope. It reports the
// first problem it finds; any problem discards the whole answer and writes
// nothing.
func Validate(answer Answer, scope Scope) (Plan, error) {
	if len(answer.Decisions) == 0 {
		return Plan{}, fmt.Errorf("food resolve: answer holds no decisions")
	}
	var out Plan
	seen := make(map[string]bool, len(answer.Decisions))
	draftNames := map[string]bool{}
	for i, d := range answer.Decisions {
		if d.Name == "" {
			return Plan{}, fmt.Errorf("food resolve: decision %d has no name", i)
		}
		if !scope.Sent[d.Name] {
			return Plan{}, fmt.Errorf("food resolve: decision %d names %q, which was not asked", i, d.Name)
		}
		if seen[d.Name] {
			return Plan{}, fmt.Errorf("food resolve: %q is decided twice", d.Name)
		}
		seen[d.Name] = true
		hasMapping := d.IngredientID != ""
		hasDraft := d.NewIngredient != nil
		if hasMapping == hasDraft {
			return Plan{}, fmt.Errorf("food resolve: %q needs exactly one of ingredient_id and new_ingredient", d.Name)
		}
		if hasMapping {
			if _, err := uuid.Parse(d.IngredientID); err != nil {
				return Plan{}, fmt.Errorf("food resolve: %q maps to %q, not an ingredient id", d.Name, d.IngredientID)
			}
			if !scope.Approved[d.IngredientID] {
				return Plan{}, fmt.Errorf("food resolve: %q maps to unknown ingredient %q", d.Name, d.IngredientID)
			}
			out.Mappings = append(out.Mappings, Mapping{Name: d.Name, IngredientID: d.IngredientID})
			continue
		}
		draft, err := validateDraft(i, d.Name, d.NewIngredient, scope, draftNames)
		if err != nil {
			return Plan{}, err
		}
		out.Drafts = append(out.Drafts, draft)
	}
	return out, nil
}

// validateDraft checks one new-ingredient proposal: a non-empty canonical
// name no ingredient already holds, a known aisle, known codes and positive
// weights.
func validateDraft(i int, rawNorm string, in *NewIngredient, scope Scope, draftNames map[string]bool) (Draft, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return Draft{}, fmt.Errorf("food resolve: decision %d names an empty ingredient", i)
	}
	norm := normName(name)
	if norm == "" {
		return Draft{}, fmt.Errorf("food resolve: %q folds to an empty name", name)
	}
	if scope.Taken[norm] {
		return Draft{}, fmt.Errorf("food resolve: %q is already in the dictionary", name)
	}
	if draftNames[norm] {
		return Draft{}, fmt.Errorf("food resolve: %q is proposed twice", name)
	}
	draftNames[norm] = true
	if !scope.Aisles[in.Aisle] {
		return Draft{}, fmt.Errorf("food resolve: %q names unknown aisle %q", name, in.Aisle)
	}
	protein := in.ProteinKind
	if protein == "" {
		protein = "none"
	}
	if !slicesContains(seed.ProteinKinds, protein) {
		return Draft{}, fmt.Errorf("food resolve: %q names unknown protein kind %q", name, in.ProteinKind)
	}
	for _, s := range in.Synonyms {
		if strings.TrimSpace(s) == "" {
			return Draft{}, fmt.Errorf("food resolve: %q names an empty synonym", name)
		}
	}
	for _, a := range in.Allergens {
		if !slicesContains(seed.Allergens, a) {
			return Draft{}, fmt.Errorf("food resolve: %q names unknown allergen %q", name, a)
		}
	}
	if in.PieceGrams != nil && *in.PieceGrams <= 0 {
		return Draft{}, fmt.Errorf("food resolve: %q has non-positive piece grams", name)
	}
	if in.MlGrams != nil && *in.MlGrams <= 0 {
		return Draft{}, fmt.Errorf("food resolve: %q has non-positive ml grams", name)
	}
	var shelf *int32
	if in.DefaultShelfDays != nil {
		days := *in.DefaultShelfDays
		if days != float64(int32(days)) || days <= 0 {
			return Draft{}, fmt.Errorf("food resolve: %q has non-positive shelf days", name)
		}
		n := int32(days)
		shelf = &n
	}
	return Draft{
		For: rawNorm, Name: name, Synonyms: append([]string{}, in.Synonyms...),
		Aisle: in.Aisle, ProteinKind: protein, Staple: in.Staple, Spicy: in.Spicy,
		Allergens:        append([]string{}, in.Allergens...),
		PieceGrams:       in.PieceGrams,
		MlGrams:          in.MlGrams,
		DefaultShelfDays: shelf,
	}, nil
}

// slicesContains reports whether list holds v.
func slicesContains(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

// SchemaValid reports whether Schema parses as a JSON Schema document. The
// test pins it so an edit that breaks the JSON fails fast.
func SchemaValid() error {
	var v any
	if err := json.NewDecoder(bytes.NewReader([]byte(Schema))).Decode(&v); err != nil {
		return fmt.Errorf("food resolve: schema is not JSON: %w", err)
	}
	return nil
}
