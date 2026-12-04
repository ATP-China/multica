import { hasTurkishWords, needsTranslation, type TranslationLanguage } from "@multica/core/translation";

const IDENTIFIER = /^[a-z][a-z0-9]*-\d+$/i;
const DATE = /^(?:jan|feb|mar|apr|may|jun|jul|aug|sept?|oct|nov|dec)\.?\s+\d{1,2}(?:,?\s+\d{4})?$/i;
const RELATIVE_TIME = /^(?:updated\s+)?\d+\s*(?:s|m|h|d|w|mo|y|seconds?|minutes?|hours?|days?|weeks?|months?|years?)\s+ago$/i;
const ADDRESS = /^(?:(?:[a-z][a-z0-9+.-]*:\/\/|www\.)\S+|(?:mailto:)?[^\s@]+@[^\s@]+\.[^\s@]+)$/i;
const NON_LATIN_LETTER = /[^\p{Script=Latin}\P{L}]/u;
const TURKISH_LETTER = /[ğışİçöüĞŞÇÖÜ]/;

export function shouldDomTranslate(text: string, targetLanguage: TranslationLanguage): boolean {
  const trimmed = text.trim();
  if (trimmed.length < 2 || trimmed.length > 1000 || !/\p{L}/u.test(trimmed) ||
    IDENTIFIER.test(trimmed) || DATE.test(trimmed) || RELATIVE_TIME.test(trimmed) || ADDRESS.test(trimmed)) {
    return false;
  }

  const needs = needsTranslation(trimmed, targetLanguage, "plain");
  const nonLatin = NON_LATIN_LETTER.test(trimmed);
  if (targetLanguage === "en") {
    return nonLatin || TURKISH_LETTER.test(trimmed) || hasTurkishWords(trimmed) ||
      (needs && /[^\P{L}A-Za-z]/u.test(trimmed));
  }
  if (targetLanguage === "tr" && nonLatin) return true;

  const isIdentifier = /^[a-z0-9]{1,3}$/i.test(trimmed) ||
    (/^[a-z0-9_.-]+$/i.test(trimmed) && /[._-]/.test(trimmed));
  if (isIdentifier) return false;
  return needs && (targetLanguage !== "tr" || (!TURKISH_LETTER.test(trimmed) && !hasTurkishWords(trimmed)));
}
