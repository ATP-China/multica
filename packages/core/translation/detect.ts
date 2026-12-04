import type { TranslationFormat, TranslationLanguage } from "./types";

const ENGLISH_WORDS = new Set(
  "a about after all also am an and are as at be been before but by can could did do for from had has have hello here how i if in is it just me my no not of on one or our out please so some that the their them then there these they this to up use was we were what when where which who will with world would you your thanks thank done yes ready".split(" "),
);
const TURKISH_WORDS = new Set(
  "ama ben bir bu çok daha degil değil için ile kadar merhaba nasıl olan olarak sonra teşekkür var ve veya yok yeni".split(" "),
);
const ENGLISH_LABEL_WORDS = new Set("backlog code development progress review testing".split(" "));
const TURKISH_LABEL_WORDS = new Set("bekliyor devam geliştirme inceleme onay tasarım".split(" "));

export function hasTurkishWords(text: string): boolean {
  const words = text.toLocaleLowerCase("tr").match(/\p{L}+/gu) ?? [];
  return words.some((word) => TURKISH_WORDS.has(word) || TURKISH_LABEL_WORDS.has(word));
}

function markdownProse(content: string): string {
  return content
    .replace(/^ {0,3}(`{3,}|~{3,})[^\n]*(?:\n|$)[\s\S]*?(?:^ {0,3}\1[`~]*[ \t]*\r?$|(?![\s\S]))/gm, " ")
    .replace(/^(?: {4}|\t)\S.*$/gm, " ")
    .replace(/(`+)[^`]+\1/g, " ")
    .replace(/!?\[[^\]\n]*\]\([^\n)]*\)/g, " ");
}

function plainProse(content: string): string {
  return content
    .replace(/\b(?:GET|HEAD|POST|PUT|PATCH|DELETE|OPTIONS)[ \t]+(?=\/|api\/)/g, " ")
    .replace(/(?<![\w.~%{}/-])[\w.~%{}-]*\/:?[\w.~%{}-]+(?:\/:?[\w.~%{}-]+)*\/?(?:[?#][\w.~%{}&=+#/?-]*)?/g, " ")
    .replace(/\b[A-Z][A-Z0-9]*-\d+\b/gi, " ")
    .replace(/\b[A-Za-z_$][\w$]*(?:\.[A-Za-z_$][\w$]*)+\b(?:\(\))?/g, " ");
}

export function needsTranslation(content: string, target: TranslationLanguage, format: TranslationFormat = "markdown"): boolean {
  const withoutUrls = (format === "markdown" ? markdownProse(content) : content)
    .replace(/\b(?:https?:\/\/|mailto:|www\.)[^\s<>]+/gi, " ")
    .trim();
  const prose = format === "plain" ? plainProse(withoutUrls).trim() : withoutUrls;

  if (!prose ||
    /^(?:\$\s+|(?:const|let|var)\s+[\w$]+\s*=|(?:function|def|fn)\s+[\w$]+\s*\()/.test(prose) ||
    /^(?:[\w$.]+\([^\n]*\);?|[\w.-]+@[\w.-]+\.\w+)$/.test(withoutUrls) ||
    (format === "markdown" && /^(?:npm|pnpm|yarn|git|docker|kubectl)\s+\S[^\n]*$/.test(prose))) return false;

  const words = prose.toLocaleLowerCase(target === "tr" ? "tr" : "en").match(/\p{L}+/gu) ?? [];
  if (!words.length) return false;
  if (target === "zh-Hans") {
    const han = prose.match(/\p{Script=Han}/gu)?.length ?? 0;
    const letters = prose.match(/\p{L}/gu)?.length ?? 0;
    return /[\p{Script=Hiragana}\p{Script=Katakana}\p{Script=Hangul}]/u.test(prose) || han / letters < 0.5;
  }
  const hasNonLatinLetters = /[^\p{Script=Latin}\P{L}]/u.test(prose);
  if (target === "tr") {
    if (format === "plain" && hasNonLatinLetters) return true;
    return !words.some((word) => TURKISH_WORDS.has(word) || (format === "plain" && TURKISH_LABEL_WORDS.has(word)))
      && !/[ğışİ]/.test(prose);
  }
  const english = words.filter((word) => ENGLISH_WORDS.has(word) || (format === "plain" && ENGLISH_LABEL_WORDS.has(word))).length;
  return hasNonLatinLetters || english < Math.min(2, words.length) || english / words.length < 0.3;
}
