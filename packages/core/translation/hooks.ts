"use client";

import { useCallback, useEffect, useMemo, useState } from "react";
import { translateContent } from "./client";
import { needsTranslation } from "./detect";
import { useTranslationStore } from "./store";
import { defaultTranslationLanguage, type TranslationResult } from "./types";

interface ContentTranslationOptions {
  content: string;
  phase: "streaming" | "settled";
  wsId: string | null;
  locale: string | undefined;
}

type ReadingState = TranslationResult | { status: "original" } | { status: "loading" };
type Request = Parameters<typeof translateContent>[0];

export function useContentTranslation({ content, phase, wsId, locale }: ContentTranslationOptions) {
  const mode = useTranslationStore((s) => s.mode);
  const targetLanguage = useTranslationStore((s) => s.targetLanguage) ?? defaultTranslationLanguage(locale);
  const request = useMemo(
    () => phase === "settled" && wsId && mode !== "off" && needsTranslation(content, targetLanguage)
      ? { content, wsId, targetLanguage }
      : null,
    [content, mode, phase, targetLanguage, wsId],
  );
  const [attempt, setAttempt] = useState<{ request: Request; state: ReadingState }>();
  const state: ReadingState = request && attempt?.request === request ? attempt.state : { status: "original" };

  const translate = useCallback(() => {
    if (!request) return;
    setAttempt({ request, state: { status: "loading" } });
    void translateContent(request).then((result) => {
      setAttempt((current) => current?.request === request && current.state.status === "loading"
        ? { request, state: result }
        : current);
    });
  }, [request]);

  useEffect(() => {
    if (mode === "auto") translate();
  }, [mode, translate]);

  function showOriginal() {
    if (request) setAttempt({ request, state: { status: "original" } });
  }

  return { state, canTranslate: !!request && state.status !== "skipped", translate, showOriginal };
}
