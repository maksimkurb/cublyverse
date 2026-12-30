package food

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/features/food/receipt"
	"github.com/maksimkurb/cublyverse/internal/features/food/units"
	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// receiptResolver resolves a receipt QR payload into its line items.
type receiptResolver interface {
	Resolve(ctx context.Context, raw string) (receipt.Receipt, error)
}

// WithReceipts wires the receipt QR client (Russian OFD API and Kazakh OFD
// portals, including Wipon). Without it scanning receipts answers a clear
// configuration error.
func WithReceipts(r receiptResolver) Option {
	return func(s *Service) { s.receipts = r }
}

// ReceiptItem is one basic cooking product parsed from a receipt, ready for
// review and adding to "Дома".
type ReceiptItem struct {
	IngredientID string
	Name         string
	RawName      string
	Qty          float64
	Unit         string
}

// ReceiptParseResult is the outcome of parsing a receipt QR code. Nothing is
// stored yet; the client confirms the items it wants.
type ReceiptParseResult struct {
	Merchant string
	Date     string
	Total    *float64
	Items    []ReceiptItem
	Skipped  int
}

// ReceiptApplyItem is one selected product to add to "Дома".
type ReceiptApplyItem struct {
	IngredientID string
	Qty          *float64
	Unit         string
}

// ReceiptApplyResult reports how many "Дома" rows were created or updated.
type ReceiptApplyResult struct {
	Saved int
}

var receiptBarcodePrefixRE = regexp.MustCompile(`^\s*\d{6,}\s+`)
var receiptPackageAmountRE = regexp.MustCompile(`(?i)(\d+(?:[.,]\d+)?)\s*(кг|килограмм[а-яё]*|г|гр|грамм[а-яё]*|мл|литр[а-яё]*|л)(?:[^а-яёa-z]|$)`)
var receiptTrailingQtyRE = regexp.MustCompile(`(?i)^(.*\S)\s+(\d+(?:[.,]\d+)?)\s*(шт\.?|штук[а-яё]*|штучк[а-яё]*|кг|г|гр|грамм[а-яё]*|мл|л|литр[а-яё]*|упак[а-яё]*|уп\.?|пачк?[а-яё]*|пуч[а-яё]*|ст\.?\s*л\.?|ч\.?\s*л\.?)?\s*$`)

// splitTrailingQuantity pulls a quantity accidentally placed into a product
// name: «Картофель 3шт» → («Картофель», 3, pcs). It is used to normalize agent
// proposals before storing.
func splitTrailingQuantity(name string, qty *float64, unit *string) (string, *float64, *string) {
	clean := strings.TrimSpace(name)
	m := receiptTrailingQtyRE.FindStringSubmatch(clean)
	if m == nil {
		return clean, qty, unit
	}
	product := strings.TrimSpace(m[1])
	if product == "" {
		return clean, qty, unit
	}
	parsedQty, err := strconv.ParseFloat(strings.ReplaceAll(m[2], ",", "."), 64)
	if err != nil || parsedQty <= 0 {
		return clean, qty, unit
	}
	parsedUnit, uerr := normalizeUnit(m[3])
	if m[3] != "" && uerr != nil {
		return clean, qty, unit
	}
	// The name carried the amount; use it when qty is absent or a bogus 1.
	if qty == nil || *qty <= 1 {
		q := parsedQty
		qty = &q
	}
	if parsedUnit != "" && (unit == nil || *unit == "") {
		u := parsedUnit
		unit = &u
	}
	return product, qty, unit
}

var receiptMultiplierSuffixRE = regexp.MustCompile(`(?i)\s*\(\s*[xх×]\s*\d+(?:[.,]\d+)?\s*\)\s*$`)

// normalizeProposalOpsQty fixes agent answers that put the amount into the
// product name («Картофель 3шт (x1)» or «морковь 3 шт») with qty 1: the name
// becomes the product, the amount moves to qty and unit.
func normalizeProposalOpsQty(ops []ProposalOp) []ProposalOp {
	out := make([]ProposalOp, len(ops))
	copy(out, ops)
	for i := range out {
		op := &out[i]
		if (op.Op != OpShopAdd && op.Op != OpPantryUpsert) || op.Name == nil {
			continue
		}
		name := strings.TrimSpace(receiptMultiplierSuffixRE.ReplaceAllString(*op.Name, ""))
		clean, qty, unit := splitTrailingQuantity(name, op.Qty, op.Unit)
		if clean != *op.Name {
			v := clean
			op.Name = &v
		}
		op.Qty = qty
		op.Unit = unit
	}
	return out
}

// Basic cooking products: receipt lines that are sweets, drinks, household
// goods, pet food or chemicals never reach "Дома", even when a line happens to
// share a word with a dictionary ingredient.
var receiptNonBasicWords = []string{
	"конфет", "шоколад", "печен", "пряник", "вафл", "торт", "пирожн", "кекс", "морожен",
	"батончик", "драже", "карамел", "мармелад", "зефир", "пастил", "халв", "лукум",
	"варень", "джем", "сгущ", "сироп",
	"напит", "сок", "нектар", "морс", "газиров", "лимонад", "чай", "кофе", "какао",
	"пиво", "шампан", "водк", "алког", "коньяк", "виски",
	"сигарет", "табак", "вейп",
	"зубн", "шампун", "мыло", "дезодор", "антиперсп", "крем", "помад", "прокладк",
	"подгузн", "салфет", "туалетн", "бумаг", "ватн", "пластыр", "бинт", "лекар",
	"витамин", "таблет", "стиральн", "чистящ", "моющ", "средств", "белизн", "губк",
	"тряпк", "мешк", "пакет", "плёнк", "пленк", "фольг", "перчатк", "корм", "наполнител",
	"игрушк", "батаре", "лампоч", "свеч", "спичк", "зажигал", "щетк", "щётк",
}

// isBasicCookingName rejects sweets, drinks, household goods and other
// non-cooking lines by raw or canonical name. Keywords match the beginning of
// a word, so «морс» never catches «заморская».
func isBasicCookingName(raw, canonical string) bool {
	for _, candidate := range []string{raw, canonical} {
		norm := normalizeReceiptText(candidate)
		if norm == "" {
			continue
		}
		if norm == "паста" || strings.HasPrefix(norm, "паста для") {
			return false
		}
		for _, word := range strings.Fields(norm) {
			if receiptNonBasicExact[word] {
				return false
			}
			for _, blocked := range receiptNonBasicWords {
				if strings.HasPrefix(word, blocked) {
					return false
				}
			}
		}
	}
	return true
}

// Words that would over-match as prefixes («вино» vs «виноград», «кола» vs
// «колбаса») are checked as whole words only. Water is a drink, not a cooking
// product, but its stem also starts «водоросли» («водоросли» is seaweed), so
// only the noun forms are blocked.
var receiptNonBasicExact = map[string]bool{
	"вино": true, "вина": true, "вином": true, "вине": true,
	"винный": true, "винная": true, "винное": true, "винные": true,
	"кола": true, "колы": true, "колой": true, "пепси": true, "спрайт": true, "фанта": true,
	"вода": true, "воды": true, "воду": true, "водой": true, "воде": true,
}

func normalizeReceiptText(s string) string {
	s = strings.ToLower(strings.ReplaceAll(s, "ё", "е"))
	fields := strings.FieldsFunc(s, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	return strings.Join(fields, " ")
}

func cleanReceiptItemName(raw string) string {
	s := strings.TrimSpace(raw)
	s = receiptBarcodePrefixRE.ReplaceAllString(s, "")
	s = strings.Trim(s, " \t\r\n.,;:-—–\"'«»")
	return s
}

// recognizeReceiptItem finds the reference ingredient behind a receipt line.
// Receipt names often carry a brand, fat percentage or pack weight after the
// product ("Молоко 3.2% 1л", "Картофель продовольственный 1 кг"); the matcher
// tries the full text first and then its leading word groups, so the result is
// the canonical base product rather than the branded line.
func (s *Service) recognizeReceiptItem(ctx context.Context, clean string) (pgtype.UUID, bool, error) {
	if id, ok, err := s.recognize(ctx, clean); err != nil || ok {
		return id, ok, err
	}
	tokens := receiptTokens(clean)
	limit := 3
	if len(tokens) < limit {
		limit = len(tokens)
	}
	for n := limit; n >= 1; n-- {
		candidate := strings.Join(tokens[:n], " ")
		if normalizeReceiptText(candidate) == normalizeReceiptText(clean) {
			continue
		}
		if id, ok, err := s.recognize(ctx, candidate); err != nil || ok {
			return id, ok, err
		}
	}
	return pgtype.UUID{}, false, nil
}

func receiptTokens(s string) []string {
	fields := strings.FieldsFunc(s, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		f = strings.TrimSpace(f)
		if f != "" && hasLetter(f) {
			out = append(out, f)
		}
	}
	return out
}

func hasLetter(s string) bool {
	for _, r := range s {
		if unicode.IsLetter(r) {
			return true
		}
	}
	return false
}

// ParseReceipt resolves a receipt QR code and returns only basic cooking
// products matched to approved reference ingredients. Nothing is written.
func (s *Service) ParseReceipt(ctx context.Context, userID, workspaceID, rawQR string) (ReceiptParseResult, error) {
	if _, err := s.Space(ctx, userID, workspaceID); err != nil {
		return ReceiptParseResult{}, err
	}
	raw := strings.TrimSpace(rawQR)
	if raw == "" {
		return ReceiptParseResult{}, invalid("Пустой QR-код.")
	}
	if len(raw) > 4096 {
		return ReceiptParseResult{}, invalid("QR-код слишком длинный.")
	}
	if s.receipts == nil {
		return ReceiptParseResult{}, invalid("Сканирование чеков не настроено на сервере.")
	}
	parsed, err := s.receipts.Resolve(ctx, raw)
	if err != nil {
		slog.WarnContext(ctx, "food receipt resolve failed", slog.String("error", err.Error()))
		switch {
		case errors.Is(err, receipt.ErrUnsupportedQR):
			return ReceiptParseResult{}, invalid("Это не похоже на QR-код фискального чека. Поддерживаются чеки России и Казахстана (oofd.kz, ofd1.kz, wipon.kz).")
		case errors.Is(err, receipt.ErrNotFound):
			return ReceiptParseResult{}, invalid("Чек не найден в открытых сервисах ОФД (Первый ОФД, OFD.ru). Возможно, чек ещё не передан в ФНС или его обслуживает другой ОФД.")
		default:
			return ReceiptParseResult{}, invalid("Не удалось получить чек из ОФД. Попробуйте ещё раз позже.")
		}
	}
	out := ReceiptParseResult{Merchant: parsed.Merchant, Date: parsed.Date, Items: []ReceiptItem{}}
	if parsed.Total > 0 {
		total := parsed.Total
		out.Total = &total
	}
	lines := make([]receiptLine, 0, len(parsed.Items))
	for _, it := range parsed.Items {
		line := receiptLine{item: it, raw: strings.TrimSpace(it.Name)}
		clean := cleanReceiptItemName(line.raw)
		// Deterministic pass: a line that is obviously not for cooking, or
		// that the dictionary does not know, gets no suggestion.
		if clean != "" && isBasicCookingName(clean, "") {
			id, ok, err := s.recognizeReceiptItem(ctx, clean)
			if err != nil {
				return ReceiptParseResult{}, err
			}
			if ok {
				line.id = id
			}
		}
		lines = append(lines, line)
	}
	decisions := make([]pgtype.UUID, len(lines))
	for i, l := range lines {
		decisions[i] = l.id
	}
	// Neural review pass: confirm, fix or skip the deterministic matches and
	// rescue missed base products. It runs only when the food agent profile is
	// configured and the prompt stays bounded; a failure keeps the
	// deterministic decisions.
	if len(lines) > 0 && len(lines) <= receiptVerifyMaxLines && s.markup != nil && s.markup.Configured() {
		if reviewed, ok := s.verifyReceiptItemsWithLLM(ctx, lines); ok {
			decisions = reviewed
		}
	}
	return s.aggregateReceiptItems(ctx, out, lines, decisions)
}

// receiptLine is one resolved receipt line: the raw item and the
// deterministic dictionary match (id is invalid when the line is non-basic,
// unknown or nameless).
type receiptLine struct {
	item receipt.Item
	raw  string
	id   pgtype.UUID
}

// aggregateReceiptItems turns the per-line decisions into the final result:
// every chosen ingredient is checked against the approved dictionary and the
// non-basic filter, its quantity and unit are extracted from the receipt line,
// and rows of the same ingredient and unit are summed.
func (s *Service) aggregateReceiptItems(ctx context.Context, out ReceiptParseResult, lines []receiptLine, decisions []pgtype.UUID) (ReceiptParseResult, error) {
	var ids []pgtype.UUID
	seen := map[pgtype.UUID]bool{}
	for _, id := range decisions {
		if id.Valid && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	info, err := s.ingredientInfo(ctx, ids)
	if err != nil {
		return ReceiptParseResult{}, err
	}
	type agg struct {
		entry ReceiptItem
	}
	order := []string{}
	byKey := map[string]*agg{}
	skipped := 0
	for i, line := range lines {
		id := decisions[i]
		if !id.Valid {
			skipped++
			continue
		}
		in, ok := info[id]
		if !ok || in.Status != "approved" || !isBasicCookingName(line.raw, in.Name) {
			skipped++
			continue
		}
		qty, unit := receiptItemQuantity(line.item, in)
		key := workspace.FormatID(in.ID) + "\x00" + unit
		if existing, ok := byKey[key]; ok {
			existing.entry.Qty = roundQty(existing.entry.Qty + qty)
			continue
		}
		byKey[key] = &agg{entry: ReceiptItem{
			IngredientID: workspace.FormatID(in.ID),
			Name:         in.Name,
			RawName:      line.raw,
			Qty:          qty,
			Unit:         unit,
		}}
		order = append(order, key)
	}
	for _, key := range order {
		out.Items = append(out.Items, byKey[key].entry)
	}
	out.Skipped = skipped
	return out, nil
}

// receiptItemQuantity maps a receipt line's quantity to a pantry amount and
// unit: explicit provider unit, a pack amount from the name when one piece is
// bought ("Молоко 1л"), kg for fractional weighed quantities, otherwise pcs.
func receiptItemQuantity(it receipt.Item, in db.FoodIngredientsByIDsRow) (float64, string) {
	qty := it.Quantity
	if qty <= 0 || math.IsNaN(qty) || math.IsInf(qty, 0) {
		qty = 1
	}
	if rawUnit := strings.TrimSpace(it.Unit); rawUnit != "" {
		if code, err := normalizeUnit(rawUnit); err == nil && code != "" {
			return roundQty(qty), code
		}
	}
	if math.Abs(qty-1) < 1e-9 {
		if amount, unit, ok := packageAmountInName(it.Name); ok {
			return amount, unit
		}
	}
	if math.Abs(qty-math.Round(qty)) > 1e-6 {
		lower := strings.ToLower(it.Name)
		switch {
		case strings.Contains(lower, "мл"):
			return roundQty(qty), "ml"
		case strings.Contains(lower, "л"):
			return roundQty(qty), "l"
		}
		return roundQty(qty), "kg"
	}
	return roundQty(qty), "pcs"
}

func packageAmountInName(name string) (float64, string, bool) {
	matches := receiptPackageAmountRE.FindAllStringSubmatch(name, -1)
	if len(matches) == 0 {
		return 0, "", false
	}
	last := matches[len(matches)-1]
	rawQty := strings.ReplaceAll(last[1], ",", ".")
	var qty float64
	if _, err := fmt.Sscanf(rawQty, "%f", &qty); err != nil || qty <= 0 {
		return 0, "", false
	}
	unit, err := normalizeUnit(last[2])
	if err != nil || unit == "" {
		return 0, "", false
	}
	return roundQty(qty), unit, true
}

func roundQty(v float64) float64 {
	return math.Round(v*100) / 100
}

// ApplyReceiptItems adds the selected receipt products to "Дома". An existing
// row of the same product in the same place gets the quantity added when the
// units are compatible (or converted to grams); otherwise it is updated with
// the new quantity. Every item is validated before any row is written.
func (s *Service) ApplyReceiptItems(ctx context.Context, userID, workspaceID string, items []ReceiptApplyItem) (ReceiptApplyResult, error) {
	if len(items) == 0 {
		return ReceiptApplyResult{}, invalid("Выберите хотя бы один продукт.")
	}
	if len(items) > 100 {
		return ReceiptApplyResult{}, invalid("За раз можно добавить не больше 100 продуктов.")
	}
	ws, today, err := s.spaceToday(ctx, userID, workspaceID)
	if err != nil {
		return ReceiptApplyResult{}, err
	}
	type prepared struct {
		in     db.FoodIngredientsByIDsRow
		qty    *float64
		unit   string
		locked bool
	}
	ready := make([]prepared, 0, len(items))
	for _, item := range items {
		in, err := s.approvedIngredient(ctx, item.IngredientID)
		if err != nil {
			return ReceiptApplyResult{}, err
		}
		if item.Qty != nil && (*item.Qty < 0 || math.IsNaN(*item.Qty) || math.IsInf(*item.Qty, 0)) {
			return ReceiptApplyResult{}, invalid("Количество не может быть отрицательным.")
		}
		var unit string
		if item.Unit != "" {
			u, err := normalizeUnit(item.Unit)
			if err != nil {
				return ReceiptApplyResult{}, err
			}
			unit = u
		}
		ready = append(ready, prepared{in: in, qty: item.Qty, unit: unit})
	}
	rows, err := s.st.Queries().ListFoodPantryItems(ctx, ws)
	if err != nil {
		return ReceiptApplyResult{}, fmt.Errorf("list pantry: %w", err)
	}
	saved := 0
	for _, p := range ready {
		location := LocationForAisle(p.in.Aisle)
		rowIndex := -1
		for i := range rows {
			r := rows[i]
			if r.IngredientID.Valid && r.IngredientID == p.in.ID && r.Location == location {
				rowIndex = i
				break
			}
		}
		if rowIndex >= 0 {
			row := rows[rowIndex]
			mergedQty, mergedUnit := mergeReceiptQuantity(row, p.qty, p.unit, p.in)
			update := PantryUpdate{
				OpID: uuid.NewString(), Qty: mergedQty, Level: ptrString(LevelHave), AutoUnit: true,
			}
			if mergedUnit != "" || row.Unit != nil {
				update.Unit = &mergedUnit
			}
			if p.in.DefaultShelfDays != nil {
				if !row.ExpiresOn.Valid {
					update.ExpiresOn = pgtype.Date{Time: today.AddDate(0, 0, int(*p.in.DefaultShelfDays)), Valid: true}
				} else if _, expired := Expiry(row.ExpiresOn, today); expired {
					update.ExpiresOn = pgtype.Date{Time: today.AddDate(0, 0, int(*p.in.DefaultShelfDays)), Valid: true}
				}
			}
			updated, err := s.UpdatePantryItem(ctx, userID, workspaceID, workspace.FormatID(row.ID), update)
			if err != nil {
				return ReceiptApplyResult{}, err
			}
			rows[rowIndex] = updated.FoodPantryItem
			saved++
			continue
		}
		var qty *float64
		if p.qty != nil {
			v := roundQty(*p.qty)
			qty = &v
		}
		added, err := s.AddPantryItem(ctx, userID, workspaceID, PantryInput{
			ID: uuid.NewString(), IngredientID: workspace.FormatID(p.in.ID), Name: p.in.Name,
			Qty: qty, Unit: p.unit, Level: LevelHave, AutoUnit: true,
		})
		if err != nil {
			return ReceiptApplyResult{}, err
		}
		rows = append(rows, added.FoodPantryItem)
		saved++
	}
	return ReceiptApplyResult{Saved: saved}, nil
}

func ptrString(s string) *string { return &s }

// mergeReceiptQuantity combines an existing pantry row with a new receipt
// amount: same units add, convertible units sum in grams, incompatible ones
// take the new amount; a missing new quantity keeps the existing one.
func mergeReceiptQuantity(row db.FoodPantryItem, newQty *float64, newUnit string, in db.FoodIngredientsByIDsRow) (*float64, string) {
	existingUnit := ""
	if row.Unit != nil {
		existingUnit = *row.Unit
	}
	if newQty == nil {
		if row.Qty != nil {
			v := *row.Qty
			return &v, existingUnit
		}
		return nil, existingUnit
	}
	newQtyVal := roundQty(*newQty)
	if row.Qty == nil {
		return &newQtyVal, newUnit
	}
	oldQty := *row.Qty
	if sameUnit(existingUnit, newUnit) {
		sum := roundQty(oldQty + newQtyVal)
		unit := existingUnit
		if unit == "" {
			unit = newUnit
		}
		return &sum, unit
	}
	oldG, oldOK := ingredientGrams(in, oldQty, existingUnit)
	newG, newOK := ingredientGrams(in, newQtyVal, newUnit)
	if oldOK && newOK {
		sum := roundQty(oldG + newG)
		return &sum, "g"
	}
	return &newQtyVal, newUnit
}

func sameUnit(a, b string) bool {
	if a == "" {
		a = "pcs"
	}
	if b == "" {
		b = "pcs"
	}
	return a == b
}

func ingredientGrams(in db.FoodIngredientsByIDsRow, qty float64, unit string) (float64, bool) {
	own := 0.0
	if len(in.UnitGrams) > 0 {
		var weights map[string]float64
		if json.Unmarshal(in.UnitGrams, &weights) == nil {
			own = weights[unit]
		}
	}
	if own <= 0 {
		if g, ok := units.DefaultGrams(unit); ok {
			own = g
		} else if in.PieceGrams != nil {
			own = *in.PieceGrams
		}
	}
	// A «шт» on a receipt is what was bought. Where the pack weight is unknown
	// the piece stays, so a merge never drops the amount already there.
	if unit == "pcs" || unit == "" {
		if g := newWeights(in.PieceGrams, in.MlGrams, in.UnitGrams, in.SuggestUnit).shop; g > 0 {
			own = g
		} else if in.PieceGrams != nil {
			own = *in.PieceGrams
		}
	}
	ml := 0.0
	if in.MlGrams != nil {
		ml = *in.MlGrams
	}
	return units.Grams(qty, unit, own, ml)
}
