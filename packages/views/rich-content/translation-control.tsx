"use client";

import type { useContentTranslation } from "@multica/core/translation";
import { Button } from "@multica/ui/components/ui/button";
import { Globe } from "@multica/ui/icons";
import { useT } from "../i18n";

function translationSourceName(sourceLanguage: string, locale: string | undefined): string | undefined {
  try {
    return new Intl.DisplayNames(locale, { type: "language", fallback: "none" }).of(sourceLanguage);
  } catch {
    return undefined;
  }
}

export function TranslationControl({ translation, locale }: {
  translation: ReturnType<typeof useContentTranslation>;
  locale: string | undefined;
}) {
  const { t } = useT("editor");
  const { state, translate, showOriginal } = translation;

  const translated = state.status === "ok";
  const loading = state.status === "loading";
  const source = translated ? translationSourceName(state.sourceLanguage, locale) : undefined;

  return (
    <div data-find-ignore data-translation-control aria-live="polite" className="mb-1.5 flex min-w-0 items-center gap-x-1.5 text-caption text-muted-foreground">
      {translated && (
        <>
          <span className="truncate">{source ? t(($) => $.translation.from, { language: source }) : t(($) => $.translation.translated)}</span>
          <span aria-hidden="true">·</span>
        </>
      )}
      <Button
        type="button"
        variant="link"
        size="xs"
        className="-ml-1 h-auto min-h-6 px-1 text-muted-foreground hover:text-foreground"
        aria-disabled={loading}
        onClick={(event) => {
          event.stopPropagation();
          if (translated) showOriginal();
          else if (!loading) translate();
        }}
      >
        {!translated && <Globe className="size-3" aria-hidden="true" />}
        {translated ? t(($) => $.translation.show_original) : loading ? t(($) => $.translation.loading)
          : state.status === "error" ? t(($) => $.translation.retry) : t(($) => $.translation.translate)}
      </Button>
    </div>
  );
}
