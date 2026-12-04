// @vitest-environment node
import { expect, it } from "vitest";
import { useTranslationCopy } from "./copy";

it.each([
  [undefined, "en", "Content translation"],
  ["es", "en", "Content translation"],
  ["en-US", "en", "Content translation"],
  ["zh", "zh-Hans", "内容翻译"],
  ["zh-CN", "zh-Hans", "内容翻译"],
  ["zh-Hans", "zh-Hans", "内容翻译"],
  ["zh-Hant", "zh-Hant", "內容翻譯"],
  ["zh-TW", "zh-Hant", "內容翻譯"],
  ["zh-HK", "zh-Hant", "內容翻譯"],
  ["tr", "tr", "İçerik çevirisi"],
  ["tr-TR", "tr", "İçerik çevirisi"],
])("provides translation copy for %s", (locale, normalized, label) => {
  const copy = useTranslationCopy(locale);
  expect(copy.locale).toBe(normalized);
  expect(copy.menu.label).toBe(label);
  expect(copy.languages).toEqual({ "zh-Hans": "简体中文", en: "English", tr: "Türkçe" });
});
