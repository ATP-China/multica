// @vitest-environment node
import { describe, expect, it } from "vitest";
import { needsTranslation } from "./detect";
import { defaultTranslationLanguage, type TranslationLanguage } from "./types";

describe("translation eligibility", () => {
  it.each([
    "",
    "123 — 👍 …",
    "https://example.com/notes?lang=tr",
    "[Migration guide](https://example.com)\n<https://example.com>",
    "`npm run build`",
    "~~~python\nprint('Merhaba')\n~~~",
    "```js\nconst hello = '你好';",
    "    print('Merhaba')",
    "const description = '你好';",
    "$ pnpm test",
  ])("skips non-prose %j", (content) => {
    expect(needsTranslation(content, "en")).toBe(false);
  });

  it("skips obvious target-language prose", () => {
    expect(needsTranslation("Hello world! This is the next step.", "en")).toBe(false);
    expect(needsTranslation("這是更新後的說明。", "zh-Hans")).toBe(false);
    expect(needsTranslation("Merhaba, bu yeni bir örnek.", "tr")).toBe(false);
  });

  it("keeps foreign prose eligible with links, fences, and technical terms", () => {
    expect(needsTranslation("你好，已修复 API。 [详情](https://example.com)", "en")).toBe(true);
    expect(needsTranslation("```js\nconsole.log('Hello world');\n```\n\nTrabajo terminado.", "en")).toBe(true);
    expect(needsTranslation("新機能の説明です。", "zh-Hans")).toBe(true);
    expect(needsTranslation("The migration is ready.", "tr")).toBe(true);
    expect(needsTranslation("> Bonjour à toute l’équipe.", "en")).toBe(true);
  });

  it.each([
    "POS-1024",
    "pos-1024",
    "PosController.foo",
    "PosController.foo()",
    "/api/v1/pos/1024?active=true",
    "GET /api/v1/pos",
    "src/api/pos.ts",
    "[POS-1024] PosController.foo /api/v1/pos",
  ])("skips technical-only plain titles %j", (content) => {
    expect(needsTranslation(content, "zh-Hans", "plain")).toBe(false);
  });

  it.each<[string, TranslationLanguage, boolean]>([
    ["POS-1024 修复 PosController.foo 的收银问题", "en", true],
    ["PosController.foo(): Bu hata için yeni çözüm", "en", true],
    ["Fix POS-1024: The API at /api/v1/pos is down", "zh-Hans", true],
    ["Git ile yeni sürüm", "en", true],
    ["POS-1024 修复 PosController.foo 的收银问题 /api/v1/pos", "zh-Hans", false],
    ["POS-1024: The API at /api/v1/pos is down", "en", false],
    ["PosController.foo: Bu hata için yeni çözüm", "tr", false],
  ])("detects the prose in plain title %j for %s", (content, target, expected) => {
    expect(needsTranslation(content, target, "plain")).toBe(expected);
  });

  it.each([
    "方案评审",
    "开发中",
    "研发交付",
    "未命名视图",
    "研发测试 WIP",
    "o2o-menu日志级别调整",
    "BOH 自制品查询列表的 OperateTime 按门店时区展示",
  ])("keeps short Chinese names eligible in foreign target languages: %j", (content) => {
    expect(needsTranslation(content, "en", "plain")).toBe(true);
    expect(needsTranslation(content, "tr", "plain")).toBe(true);
    expect(needsTranslation(content, "zh-Hans", "plain")).toBe(false);
  });

  it.each<[string, TranslationLanguage, boolean]>([
    ["code review", "en", false],
    ["code review", "zh-Hans", true],
    ["code review", "tr", true],
    ["Onay Bekliyor", "tr", false],
    ["Onay Bekliyor", "en", true],
    ["Onay Bekliyor", "zh-Hans", true],
    ["方案评审 / yeni", "tr", true],
  ])("detects the target language on short labels %j for %s", (content, target, expected) => {
    expect(needsTranslation(content, target, "plain")).toBe(expected);
  });

  it("uses Simplified Chinese for both Chinese UI locales and English otherwise", () => {
    expect(defaultTranslationLanguage("zh-Hans")).toBe("zh-Hans");
    expect(defaultTranslationLanguage("zh-Hant")).toBe("zh-Hans");
    expect(defaultTranslationLanguage("ja")).toBe("en");
    expect(defaultTranslationLanguage(undefined)).toBe("en");
  });
});
