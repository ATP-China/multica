// @vitest-environment node
import { describe, expect, it } from "vitest";
import { TRANSLATION_LANGUAGES } from "@multica/core/translation";
import { shouldDomTranslate } from "./dom-filter";

const chinese = ["方案评审", "开发中", "研发交付", "未命名视图", "研发测试 WIP"];
const englishTitles = ["Design Review", "Fix login timeout"];
const turkishTitles = ["Ödeme hatası", "Ödeme sistemi", "Yeni tasarim", "Bu bir test"];
const slugs = ["shijie.lu", "dev", "lu", "cpos-openapi", "o2o-menu", "internal_tool", "WIP", "POS", "BOH"];
const metadata = [
  "", "  ", "I", "1", "1/2", "33%", "2,500.00", "· …", "👍",
  "ATP-13", "MUL-10517", "Nov 25", "Dec 16", "Dec 16, 2026", "6d ago", "2h ago", "Updated 6d ago",
  "https://example.org/审核", "www.example.org", "example@domain.com", "mailto:name@domain.com",
  "A".repeat(1001),
];

describe("shouldDomTranslate", () => {
  it.each(TRANSLATION_LANGUAGES)("skips identifiers and metadata for %s", (target) => {
    for (const text of [...metadata, ...slugs]) expect(shouldDomTranslate(text, target), text).toBe(false);
  });

  it("translates foreign language and mixed-language content into English", () => {
    for (const text of [
      ...chinese, ...turkishTitles, "  研发交付\n",
      "BOH 自制品查询列表的 OperateTime 按门店时区展示",
      "changed status from 方案评审 to Done",
      "changed status from İnceleme to Done",
      "レビュー待ち", "사용자 설정", "На проверке",
    ]) {
      expect(shouldDomTranslate(text, "en"), text).toBe(true);
    }
  });

  it("does not send English chrome and ordinary ASCII names for English translation", () => {
    for (const text of [
      ...englishTitles, "Work", "Inbox", "Projects", "Properties", "Planned", "Done", "Blocked",
      "Priority", "Lead", "Access", "Progress", "Breakdown", "Assignee", "Label", "Recent activity",
      "No issues", "Mika", "code review", "What’s new",
    ]) expect(shouldDomTranslate(text, "en"), text).toBe(false);
  });

  it("only sends foreign prose for Simplified Chinese", () => {
    for (const text of chinese) expect(shouldDomTranslate(text, "zh-Hans"), text).toBe(false);
    for (const text of [...englishTitles, ...turkishTitles]) expect(shouldDomTranslate(text, "zh-Hans"), text).toBe(true);
    expect(shouldDomTranslate("中".repeat(1000), "en")).toBe(true);
  });

  it("keeps Turkish titles intact and translates English and non-Latin content into Turkish", () => {
    for (const text of turkishTitles) expect(shouldDomTranslate(text, "tr"), text).toBe(false);
    for (const text of [...chinese, ...englishTitles, "changed status from 方案评审 to Done"]) {
      expect(shouldDomTranslate(text, "tr"), text).toBe(true);
    }
  });
});
