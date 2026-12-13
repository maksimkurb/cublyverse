// Saved recipe of the cook mode (NFR-OFF-2): after the first opening the
// full card (text, ingredients, steps) lives in IndexedDB (`idb`) and opens
// without a network. Step photos are covered by the service worker instead
// (`web/public/food-sw.js`). In tests `fake-indexeddb` backs the store.

import { openDB, type DBSchema, type IDBPDatabase } from "idb";

import type { FoodRecipeCard } from "../../api/client";

interface CookCacheDB extends DBSchema {
  recipes: {
    key: string;
    value: { id: string; savedAt: number; recipe: FoodRecipeCard };
  };
}

const DB_NAME = "food-cook";
const STORE = "recipes";

let dbPromise: Promise<IDBPDatabase<CookCacheDB> | null> | null = null;
let memoryRecipes: Map<string, { id: string; savedAt: number; recipe: FoodRecipeCard }> | null = null;

function memoryStore(): Map<string, { id: string; savedAt: number; recipe: FoodRecipeCard }> {
  if (!memoryRecipes) {
    memoryRecipes = new Map();
  }
  return memoryRecipes;
}

/** Opens the cook cache; falls back to memory when IndexedDB is missing. */
function cookDB(): Promise<IDBPDatabase<CookCacheDB> | null> {
  if (typeof indexedDB === "undefined") {
    return Promise.resolve(null);
  }
  if (!dbPromise) {
    dbPromise = openDB<CookCacheDB>(DB_NAME, 1, {
      upgrade(db) {
        db.createObjectStore(STORE, { keyPath: "id" });
      },
    }).catch(() => {
      dbPromise = null;
      return null as unknown as IDBPDatabase<CookCacheDB>;
    });
  }
  return dbPromise;
}

/** Remembers the opened recipe for the offline cook mode. */
export async function saveCookRecipe(recipe: FoodRecipeCard): Promise<void> {
  const entry = { id: recipe.id, savedAt: Date.now(), recipe };
  const db = await cookDB();
  if (!db) {
    memoryStore().set(recipe.id, entry);
    return;
  }
  await db.put(STORE, entry);
}

/** The saved recipe, or null when it was never opened on this device. */
export async function loadCookRecipe(id: string): Promise<FoodRecipeCard | null> {
  const db = await cookDB();
  if (!db) {
    return memoryStore().get(id)?.recipe ?? null;
  }
  return (await db.get(STORE, id))?.recipe ?? null;
}

/** Clears the cache; used only in tests. */
export async function clearCookCacheForTests(): Promise<void> {
  memoryRecipes = new Map();
  const db = await cookDB();
  if (db) {
    await db.clear(STORE);
  }
}
