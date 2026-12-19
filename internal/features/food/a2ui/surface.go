// Package a2ui builds A2UI v1.0 surfaces for food proposals. The backend
// emits CreateSurfaceMessage documents the A2UI renderer mounts with the
// Russian food catalog: accept/reject/edit buttons that call back through
// the typed proposal API.
package a2ui

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/maksimkurb/cublyverse/internal/features/food"
)

// CatalogID is the id of the Russian food catalog the surface uses.
const CatalogID = "https://cublyverse.maksimkurb.dev/catalog/food/v1"

// SurfaceID returns the stable surface id of a proposal.
func SurfaceID(proposalID string) string {
	return "food-proposal-" + proposalID
}

// Surface builds the A2UI v1.0 CreateSurfaceMessage of one proposal. Every
// component id is unique within the surface; button actions carry the
// proposal id so the renderer can route accept/reject/edit to the typed API.
func Surface(p food.Proposal) map[string]any {
	ids := &idGen{}

	colMainID := ids.next("col-main")
	txtExplainID := ids.next("txt-explain")
	colActionsID := ids.next("col-actions")

	// Main column children: explanation, then op lines, then the action row.
	mainChildren := []any{txtExplainID}
	for i := range p.Ops {
		mainChildren = append(mainChildren, ids.next(fmt.Sprintf("op-%d", i)))
	}
	mainChildren = append(mainChildren, colActionsID)

	// Root card: A2UI v1.0 resolves the surface root by the reserved id "root".
	card := component("Card", "root", map[string]any{
		"child":  colMainID,
		"weight": 1,
	})
	// Main column: explanation, op lines, action row.
	colMain := component("Column", colMainID, map[string]any{
		"children": mainChildren,
		"justify":  "start",
		"align":    "start",
		"weight":   1,
	})
	// Explanation text.
	txtExplain := component("Text", txtExplainID, map[string]any{
		"text":    p.Explanation,
		"variant": "body",
		"weight":  1,
	})

	components := []any{card, colMain, txtExplain}

	// Each op as its own caption line under the explanation.
	for i, op := range p.Ops {
		opTextID := mainChildren[i+1].(string)
		components = append(components, component("Text", opTextID, map[string]any{
			"text":    describeOp(op),
			"variant": "caption",
			"weight":  1,
		}))
	}

	// Horizontal action row with the three buttons. Generate the Button ids
	// once and reuse them as the row's children, otherwise the row points at
	// ids that do not exist and the renderer drops every action button.
	acceptBtnID := btnID("accept", ids)
	rejectBtnID := btnID("reject", ids)
	editBtnID := btnID("edit", ids)
	rowActions := component("Row", colActionsID, map[string]any{
		"children": []any{acceptBtnID, rejectBtnID, editBtnID},
		"justify":  "start",
		"align":    "center",
		"weight":   1,
	})
	components = append(components, rowActions)

	// Buttons, each with a label text component; only the accept action is
	// the card's primary button.
	acceptLabelID, acceptBtn := buttonComponent("accept", acceptBtnID, "Принять", "food.accept", "primary", p, ids)
	rejectLabelID, rejectBtn := buttonComponent("reject", rejectBtnID, "Отклонить", "food.reject", "outline", p, ids)
	editLabelID, editBtn := buttonComponent("edit", editBtnID, "Редактировать", "food.edit", "outline", p, ids)
	components = append(components, acceptLabelID, acceptBtn, rejectLabelID, rejectBtn, editLabelID, editBtn)

	return map[string]any{
		"version": "1.0",
		"createSurface": map[string]any{
			"surfaceId":     SurfaceID(p.ID),
			"catalogId":     CatalogID,
			"components":    components,
			"sendDataModel": false,
		},
	}
}

type idGen struct {
	n int
}

func (g *idGen) next(prefix string) string {
	g.n++
	// A2UI v1.0 component ids are UAX #31 identifiers: letters/digits, no "-".
	var b strings.Builder
	for _, r := range prefix {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 || unicode.IsDigit([]rune(b.String())[0]) {
		b.WriteString("c")
	}
	return b.String() + fmt.Sprintf("%d", g.n)
}

func component(kind, id string, props map[string]any) map[string]any {
	out := map[string]any{"component": kind, "id": id}
	for k, v := range props {
		out[k] = v
	}
	return out
}

func btnID(action string, ids *idGen) string {
	return ids.next("btn-" + action)
}

// buttonComponent returns the label text component and the button component
// for one action. The button's `child` references the label id; `buttonID` is
// the id the action column already lists as its child.
func buttonComponent(action, buttonID, label, actionName, variant string, p food.Proposal, ids *idGen) (map[string]any, map[string]any) {
	labelID := ids.next("btn-" + action + "-label")
	labelComp := component("Text", labelID, map[string]any{
		"text":    label,
		"variant": "body",
	})
	btn := component("Button", buttonID, map[string]any{
		"child":   labelID,
		"variant": variant,
		"action": map[string]any{
			"event": map[string]any{
				"name": actionName,
				"context": map[string]any{
					"proposal_id": p.ID,
					"action":      action,
				},
				"userMessage": label,
			},
		},
		"weight": 1,
	})
	return labelComp, btn
}

func describeOp(op food.ProposalOp) string {
	switch op.Op {
	case food.OpPlanSet:
		name := recipeName(op.RecipeID)
		day := opString(op.Day)
		slot := opString(op.Slot)
		servings := ""
		if op.Servings != nil {
			servings = fmt.Sprintf(" на %d порц.", *op.Servings)
		}
		return fmt.Sprintf("Поставить «%s» на %s %s%s.", name, day, slot, servings)
	case food.OpPlanClear:
		return fmt.Sprintf("Убрать блюдо с %s %s.", opString(op.Day), opString(op.Slot))
	case food.OpShopAdd:
		qty := ""
		if op.Qty != nil {
			qty = fmt.Sprintf(" %g", *op.Qty)
		}
		unit := ""
		if op.Unit != nil && *op.Unit != "" {
			unit = " " + *op.Unit
		}
		return fmt.Sprintf("Купить «%s»%s%s.", opString(op.Name), qty, unit)
	case food.OpShopSetQty:
		qty := "—"
		if op.Qty != nil {
			qty = fmt.Sprintf("%g", *op.Qty)
		}
		return fmt.Sprintf("Количество «%s»: %s %s.", opString(op.Name), qty, opString(op.Unit))
	case food.OpShopHide:
		return fmt.Sprintf("Скрыть «%s» из покупок.", opString(op.Name))
	case food.OpPantryUpsert:
		return fmt.Sprintf("Дома: «%s».", opString(op.Name))
	case food.OpPantryLevel:
		return fmt.Sprintf("Уровень «%s»: %s.", opString(op.PantryID), opString(op.Level))
	case food.OpFeedbackSet:
		stars := ""
		if op.Stars != nil {
			stars = fmt.Sprintf("%d★ ", *op.Stars)
		}
		reason := opString(op.Reason)
		if reason != "" {
			reason = " — " + reason
		}
		return fmt.Sprintf("Оценка рецепта: %s%s.", stars, reason)
	default:
		return fmt.Sprintf("Операция «%s».", op.Op)
	}
}

func opString(v *string) string {
	if v == nil {
		return ""
	}
	return *v
}

func recipeName(id *string) string {
	if id == nil {
		return "блюдо"
	}
	return *id
}
