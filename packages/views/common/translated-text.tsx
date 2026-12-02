"use client";

import { useSyncExternalStore } from "react";
import { useWorkspaceSlug } from "@multica/core/paths";
import { getCurrentSlug, getCurrentWsId, subscribeToCurrentSlug } from "@multica/core/platform";
import { useContentTranslation, useTranslationStore } from "@multica/core/translation";
import { useT } from "../i18n";

export function TranslatedText({ text, enabled = true }: { text: string; enabled?: boolean }) {
  const mode = useTranslationStore((s) => s.mode);
  const currentWsId = useSyncExternalStore(subscribeToCurrentSlug, getCurrentWsId, () => null);
  if (!enabled || mode !== "auto" || !currentWsId) return <>{text}</>;
  return <WorkspaceTranslation text={text} wsId={currentWsId} />;
}

function WorkspaceTranslation({ text, wsId }: { text: string; wsId: string }) {
  const slug = useWorkspaceSlug();
  if (!slug || slug !== getCurrentSlug()) return <>{text}</>;
  return <PlainTranslation text={text} wsId={wsId} />;
}

function PlainTranslation({ text, wsId }: { text: string; wsId: string }) {
  const { i18n } = useT("editor");
  const locale = i18n?.resolvedLanguage ?? i18n?.language;
  const { state } = useContentTranslation({ content: text, format: "plain", phase: "settled", wsId, locale });

  if (state.status !== "ok") return <>{text}</>;
  return <span title={text} data-translated-text="true">{state.translation}</span>;
}
