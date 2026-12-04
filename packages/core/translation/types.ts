import { z } from "zod";
import { parseWithFallback } from "../api/schema";

export const TRANSLATION_LANGUAGES = ["zh-Hans", "en", "tr"] as const;
export const TRANSLATION_MODES = ["auto", "manual", "off"] as const;

export type TranslationLanguage = (typeof TRANSLATION_LANGUAGES)[number];
export type TranslationMode = (typeof TRANSLATION_MODES)[number];
export type TranslationFormat = "markdown" | "plain";

export const TRANSLATION_PATH = "/api/atp-translate/v1/translations/batch";

const translatedFields = {
  id: z.string(),
  translation: z.string(),
  sourceLanguage: z.string().min(1),
  cached: z.boolean(),
};

const responseItemSchema = z.discriminatedUnion("status", [
  z.object({ ...translatedFields, status: z.literal("ok") }),
  z.object({ ...translatedFields, status: z.literal("skipped") }),
  z.object({ id: z.string(), status: z.literal("error"), error: z.string() }),
]);
const responseSchema = z.object({ items: z.array(z.unknown()) });

type ResponseItem = z.infer<typeof responseItemSchema>;
export type TranslationResult = Omit<Extract<ResponseItem, { status: "ok" }>, "id">
  | { status: "skipped" }
  | { status: "error"; error?: string };

export type BatchRequest = {
  targetLanguage: TranslationLanguage;
  mode: "content";
  items: { id: string; content: string; format: TranslationFormat }[];
};

export function parseTranslationItems(data: unknown): Map<string, ResponseItem> {
  const options = { endpoint: TRANSLATION_PATH };
  const { items } = parseWithFallback<z.infer<typeof responseSchema>>(data, responseSchema, { items: [] }, options);
  const parsed = new Map<string, ResponseItem>();
  for (const item of items) {
    const value = parseWithFallback<ResponseItem | null>(item, responseItemSchema, null, options);
    if (value) parsed.set(value.id, value);
  }
  return parsed;
}

export function defaultTranslationLanguage(locale: string | undefined): TranslationLanguage {
  return locale === "zh-Hans" || locale === "zh-Hant" ? "zh-Hans" : "en";
}
