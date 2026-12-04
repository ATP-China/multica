import type { TranslationLanguage, TranslationMode } from "@multica/core/translation";

interface TranslationCopy {
  control: {
    translate: string;
    loading: string;
    retry: string;
    retry_with_error: (error: string) => string;
    show_original: string;
    translated: string;
    from: (language: string) => string;
  };
  menu: {
    label: string;
    target_language: string;
    mode: string;
    modes: Record<TranslationMode, string>;
  };
  edit_original: string;
  back_to_preview: string;
}

export const translationLanguageNames: Record<TranslationLanguage, string> = {
  "zh-Hans": "简体中文",
  en: "English",
  tr: "Türkçe",
};

const copies = {
  en: {
    control: {
      translate: "Translate",
      loading: "Translating...",
      retry: "Translation failed. Retry",
      retry_with_error: (error) => `Translation failed (${error}). Retry`,
      show_original: "Show original",
      translated: "Translated",
      from: (language) => `Translated from ${language}`,
    },
    menu: {
      label: "Content translation",
      target_language: "Target language",
      mode: "Mode",
      modes: { auto: "Auto-translate foreign text", manual: "Translate on click", off: "Off" },
    },
    edit_original: "Edit original",
    back_to_preview: "Back to preview",
  },
  "zh-Hans": {
    control: {
      translate: "翻译",
      loading: "翻译中...",
      retry: "翻译失败，重试",
      retry_with_error: (error) => `翻译失败（${error}），重试`,
      show_original: "查看原文",
      translated: "已翻译",
      from: (language) => `译自${language}`,
    },
    menu: {
      label: "内容翻译",
      target_language: "目标语言",
      mode: "模式",
      modes: { auto: "自动翻译外语", manual: "按条点击翻译", off: "关闭" },
    },
    edit_original: "编辑原文",
    back_to_preview: "返回预览",
  },
  "zh-Hant": {
    control: {
      translate: "翻譯",
      loading: "翻譯中...",
      retry: "翻譯失敗，重試",
      retry_with_error: (error) => `翻譯失敗（${error}），重試`,
      show_original: "查看原文",
      translated: "已翻譯",
      from: (language) => `譯自${language}`,
    },
    menu: {
      label: "內容翻譯",
      target_language: "目標語言",
      mode: "模式",
      modes: { auto: "自動翻譯外語", manual: "逐則點擊翻譯", off: "關閉" },
    },
    edit_original: "編輯原文",
    back_to_preview: "返回預覽",
  },
  tr: {
    control: {
      translate: "Çevir",
      loading: "Çevriliyor...",
      retry: "Çeviri başarısız. Tekrar dene",
      retry_with_error: (error) => `Çeviri başarısız (${error}). Tekrar dene`,
      show_original: "Orijinali göster",
      translated: "Çevrildi",
      from: (language) => `Kaynak dil: ${language}`,
    },
    menu: {
      label: "İçerik çevirisi",
      target_language: "Hedef dil",
      mode: "Mod",
      modes: { auto: "Yabancı metni otomatik çevir", manual: "Tıklayınca çevir", off: "Kapalı" },
    },
    edit_original: "Orijinali düzenle",
    back_to_preview: "Önizlemeye dön",
  },
} satisfies Record<TranslationLanguage | "zh-Hant", TranslationCopy>;

export function useTranslationCopy(locale: string | undefined) {
  const [language, variant] = locale?.toLowerCase().split("-") ?? [];
  const copyLocale = language === "zh"
    ? (variant === "hant" || variant === "tw" || variant === "hk" ? "zh-Hant" : "zh-Hans")
    : language === "tr" ? "tr" : "en";
  return { ...copies[copyLocale], locale: copyLocale, languages: translationLanguageNames };
}
