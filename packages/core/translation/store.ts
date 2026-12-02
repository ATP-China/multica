import { create } from "zustand";
import { createJSONStorage, persist } from "zustand/middleware";
import { createPersistStorage } from "../platform/persist-storage";
import { defaultStorage } from "../platform/storage";
import type { TranslationFormat, TranslationLanguage, TranslationMode, TranslationResult } from "./types";

interface TranslationPreferences {
  mode: TranslationMode;
  targetLanguage: TranslationLanguage | null;
  setMode: (mode: TranslationMode) => void;
  setTargetLanguage: (targetLanguage: TranslationLanguage) => void;
}

export const useTranslationStore = create<TranslationPreferences>()(
  persist(
    (set) => ({
      mode: "auto",
      targetLanguage: null,
      setMode: (mode) => set({ mode }),
      setTargetLanguage: (targetLanguage) => set({ targetLanguage }),
    }),
    {
      name: "multica-content-translation",
      storage: createJSONStorage(() => createPersistStorage(defaultStorage)),
      partialize: ({ mode, targetLanguage }) => ({ mode, targetLanguage }),
    },
  ),
);

type CachedResult = Exclude<TranslationResult, { status: "error" }>;

const CACHE_LIMIT = 500;
const cache = new Map<string, { content: string; result: CachedResult }>();

export function translationCacheKey(wsId: string, target: TranslationLanguage, content: string, format: TranslationFormat): string {
  let hash = 0x811c9dc5;
  for (let i = 0; i < content.length; i++) {
    hash = Math.imul(hash ^ content.charCodeAt(i), 0x01000193);
  }
  return JSON.stringify([wsId, target, format, hash >>> 0]);
}

export function readCachedTranslation(key: string, content: string): CachedResult | undefined {
  const entry = cache.get(key);
  // A short hash might collide. Only reuse the result for the exact source.
  if (entry?.content !== content) return;
  cache.delete(key);
  cache.set(key, entry);
  return entry.result;
}

export function cacheTranslation(key: string, content: string, result: CachedResult) {
  cache.delete(key);
  cache.set(key, { content, result });
  const oldest = cache.keys().next().value;
  if (cache.size > CACHE_LIMIT && oldest !== undefined) cache.delete(oldest);
}

export function clearTranslationCache() {
  cache.clear();
}
