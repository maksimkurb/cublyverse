// Realistic tool results for the card tests, with the field names of the Go
// output structs (craft/mcp*.go, reminders/mcp.go, food/voice_tools.go).

const item = (over: Record<string, unknown> = {}) => ({
  id: "11111111-1111-4111-8111-111111111111",
  private: false,
  category: "beads",
  category_name: "Бисер",
  manufacturer: "PRECIOSA",
  article: "10/0 38659",
  name: "Бисер PRECIOSA 10/0 38659",
  color_name: "Синий",
  color_hex: "#1F3A93",
  color_source: "official",
  unit: "г",
  stock_qty: 12,
  in_inventory: true,
  ...over,
});

export const stockCheck = {
  results: [
    {
      ref: "PRECIOSA 38659",
      status: "in_stock",
      item_id: "11111111-1111-4111-8111-111111111111",
      name: "Бисер PRECIOSA 10/0 38659",
      manufacturer: "PRECIOSA",
      article: "38659",
      qty: 12,
      unit: "г",
      color_name: "Синий",
      color_hex: "#1F3A93",
    },
    {
      ref: "PRECIOSA 46102",
      status: "out_of_stock",
      item_id: "22222222-2222-4222-8222-222222222222",
      name: "Бисер PRECIOSA 10/0 46102",
      manufacturer: "PRECIOSA",
      article: "46102",
      qty: 0,
      unit: "г",
      color_name: "Красный",
      color_hex: "#B3261E",
      image_url: "https://img.example/46102.jpg",
    },
    { ref: "DMC 9999", status: "not_found", detail: "item not found" },
    { ref: "DMC 310", status: "ambiguous", detail: "ambiguous: pass category" },
  ],
};

export const wishAddedMany = {
  results: [
    { ref: "PRECIOSA 46102", status: "added", item_id: "22222222-2222-4222-8222-222222222222", name: "Бисер 46102", qty: 0, unit: "г" },
    { ref: "PRECIOSA 38659", status: "already_wanted", item_id: "11111111-1111-4111-8111-111111111111", name: "Бисер 38659", qty: 12, unit: "г" },
  ],
};

export const wishSingle = {
  id: "33333333-3333-4333-8333-333333333333",
  title: "Бисер 46102",
  qty_wanted: 5,
  priority: 0,
  status: "wanted",
  item: item({ id: "22222222-2222-4222-8222-222222222222", color_hex: "#B3261E" }),
  links: [],
};

export const wishList = {
  wishes: [
    {
      id: "44444444-4444-4444-8444-444444444444",
      title: "Бисер 46102",
      qty_wanted: 5,
      priority: 1,
      status: "wanted",
      item: item({ id: "22222222-2222-4222-8222-222222222222", color_hex: "#B3261E", image_url: "" }),
      links: [{ id: "l1", url: "https://shop.example/a", shop_name: "Бусинка", price: 120, currency: "RUB", in_stock: true }],
    },
    { id: "55555555-5555-4555-8555-555555555555", title: "Нитки белые", priority: 0, status: "ordered", links: [] },
    { id: "66666666-6666-4666-8666-666666666666", title: "Игла", priority: 0, status: "bought", links: [] },
  ],
};

export const inventory = {
  stock: [
    { item: item(), qty: 12, location: "коробка 1", updated_at: "2026-12-01T10:00:00Z" },
    { item: item({ id: "x2", name: "Нить DMC 310", manufacturer: "DMC", article: "310", color_hex: "#000000", unit: "шт" }), qty: 2 },
  ],
};

export const catalog = { items: [item({ stock_qty: 0, in_inventory: false })] };

export const stockEntry = { item: item({ stock_qty: 9 }), qty: 9, location: "", updated_at: "2026-12-01T10:00:00Z" };

export const project = {
  id: "77777777-7777-4777-8777-777777777777",
  name: "Колье «Море»",
  material_count: 2,
  materials: [
    { item: item(), qty_planned: 5, qty_used: 2, shortage: 0 },
    { item: item({ id: "y2", name: "Бисер 46102", color_hex: "#B3261E", stock_qty: 0 }), qty_planned: 5, qty_used: 2, shortage: 3 },
  ],
  created_at: "2026-12-01T10:00:00Z",
};

export const projectList = {
  projects: [
    { id: "p1", name: "Колье «Море»", material_count: 2, materials: [], created_at: "2026-12-01T10:00:00Z" },
    { id: "p2", name: "Браслет", material_count: 0, materials: [], created_at: "2026-12-02T10:00:00Z" },
  ],
};

export const reminder = {
  space_id: "44444444-4444-4444-8444-444444444444",
  recipient_ids: ["u1"],
  id: "88888888-8888-4888-8888-888888888888",
  message: "Выпить таблетку",
  repeat: "weekly",
  schedule_kind: "weekly",
  interval: 1,
  weekdays: ["mon", "wed", "fri"],
  start_date: "2026-12-21",
  occurrences_fired: 0,
  finished: false,
  time: "09:30+03:00",
  time_zone: "Europe/Moscow",
  repeat_minutes: 10,
  enabled: true,
  next_due_at: "2026-12-21T09:30:00+03:00",
  created_at: "2026-12-20T10:00:00+03:00",
  updated_at: "2026-12-20T10:00:00+03:00",
};

export const reminderList = { reminders: [reminder, { ...reminder, id: "r2", message: "Полить цветы", enabled: false, repeat: "daily", schedule_kind: "daily", weekdays: undefined }] };

export const recipeSearch = {
  items: [
    { id: "rec-1", title: "Борщ", servings: 4, dish_type: "soup", protein_kind: "meat", total_min: 90, kcal: 380, protein_g: 18, rating: 4.8, have: 8, have_total: 10 },
    { id: "rec-2", title: "Овсянка", servings: 1, dish_type: "main", protein_kind: "none", total_min: 10 },
  ],
};

export const recipeGet = {
  id: "rec-1",
  title: "Борщ",
  servings: 4,
  total_min: 60,
  have: 8,
  have_total: 10,
  ingredients: [
    { display: "500 г", name: "Свёкла", have: "full" },
    { display: "по вкусу", name: "Соль", have: "none" },
    { display: "Лавровый лист" },
  ],
  steps: Array.from({ length: 12 }, (_, i) => ({ pos: i + 1, text: `Шаг ${i + 1}: сделайте нужное действие подробно и не спеша.` })),
};

export const planGet = {
  week: "2026-12-21",
  entries: [
    { day: "2026-12-21", slot: "dinner", title: "Борщ", servings: 4, status: "planned", recipe_id: "rec-1" },
    { day: "2026-12-21", slot: "breakfast", title: "Овсянка", servings: 2, status: "cooked", recipe_id: "rec-2" },
    { day: "2026-12-22", slot: "lunch", title: "Плов", servings: 2, status: "planned" },
  ],
};

export const planSuggest = {
  day: "2026-12-22",
  slot: "lunch",
  current_recipe_id: "rec-3",
  current_title: "Плов",
  items: [{ recipe_id: "rec-4", title: "Гречка с грибами", reasons: ["быстро", "дома есть грибы"], total_min: 30 }],
};

export const shopping = {
  week: "2026-12-21",
  lines: [
    { product_key: "milk", name: "Молоко", qty: 2, unit: "l", bought: false, hidden: false },
    { product_key: "bread", name: "Хлеб", bought: true, hidden: false },
    { product_key: "secret", name: "Скрытое", bought: false, hidden: true },
  ],
  total: 3,
  truncated: false,
};

export const pantry = {
  items: [
    { id: "p1", name: "Молоко", qty: 1, unit: "l", level: "low", location: "fridge" },
    { id: "p2", name: "Гречка", qty: 800, unit: "g", level: "have", location: "pantry" },
    { id: "p3", name: "Сыр", level: "out", location: "fridge" },
  ],
  total: 3,
  truncated: false,
};

export const tokenCreated = {
  id: "t1",
  name: "Скрипт",
  prefix: "cv_pat_ab12",
  scopes: ["profile:read"],
  created_at: "2026-12-20T10:00:00Z",
  token: "cv_pat_ab12cdef0123456789",
  note: "Секрет показан один раз",
};
