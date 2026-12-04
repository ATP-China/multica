"use client";

import type { useContentTranslation } from "@multica/core/translation";
import { Button } from "@multica/ui/components/ui/button";
import { Globe } from "@multica/ui/icons";
import { useTranslationCopy } from "./copy";

function translationSourceName(sourceLanguage: string, locale: string | undefined): string | undefined {
  try {
    return new Intl.DisplayNames(locale, { type: "language", fallback: "none" }).of(sourceLanguage);
  } catch {
    return undefined;
  }
}

const separator = "·";

export function TranslationControl({ translation, locale }: {
  translation: ReturnType<typeof useContentTranslation>;
  locale: string | undefined;
}) {
  const copy = useTranslationCopy(locale);
  const { state, translate, showOriginal } = translation;

  const translated = state.status === "ok";
  const loading = state.status === "loading";
  const source = translated ? translationSourceName(state.sourceLanguage, copy.locale) : undefined;

  return (
    <div data-find-ignore data-translation-control aria-live="polite" className="mb-1.5 flex min-w-0 items-center gap-x-1.5 text-caption text-muted-foreground">
      {translated && (
        <>
          <span className="truncate">{source ? copy.control.from(source) : copy.control.translated}</span>
          <span aria-hidden="true">{separator}</span>
        </>
      )}
      <Button
        type="button"
        variant="link"
        size="xs"
        className="-ml-1 h-auto min-h-6 px-1 text-muted-foreground hover:text-foreground"
        aria-disabled={loading}
        title={state.status === "error" ? state.error : undefined}
        onClick={(event) => {
          event.stopPropagation();
          if (translated) showOriginal();
          else if (!loading) translate();
        }}
      >
        {!translated && <Globe className={loading ? "size-3 animate-spin motion-reduce:animate-none" : "size-3"} aria-hidden="true" />}
        {translated ? copy.control.show_original : loading ? copy.control.loading
          : state.status === "error"
            ? (state.error ? copy.control.retry_with_error(state.error) : copy.control.retry)
            : copy.control.translate}
      </Button>
    </div>
  );
}
