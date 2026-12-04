"use client";

import { useMemo, useState } from "react";
import { defaultTranslationLanguage, needsTranslation, useContentTranslation, useTranslationStore } from "@multica/core/translation";
import { useWorkspaceTranslationId } from "./use-workspace-translation-id";

interface IssueTranslation {
  titleTranslation: ReturnType<typeof useContentTranslation>;
  visibleTitle: string;
  descCanPreviewTranslation: boolean;
  descEditing: boolean;
  descReadOnly: boolean;
  mountDescEditor: boolean;
  setDescriptionEditing: (editing: boolean) => void;
}

export function useIssueTranslation({ id, wsId, locale, guest, titleEditing, title, description }: {
  id: string;
  wsId: string;
  locale: string;
  guest: boolean;
  titleEditing: boolean;
  title: string;
  description: string;
}): IssueTranslation {
  const activeWsId = useWorkspaceTranslationId();
  const translationWsId = wsId === activeWsId ? wsId : null;
  const titleTranslation = useContentTranslation({
    content: title,
    format: "plain",
    phase: "settled",
    wsId: titleEditing ? null : translationWsId,
    locale,
  });
  const mode = useTranslationStore((state) => state.mode);
  const target = useTranslationStore((state) => state.targetLanguage) ?? defaultTranslationLanguage(locale);
  const descCanPreviewTranslation = useMemo(
    () => !guest && !!translationWsId && mode !== "off" && needsTranslation(description, target),
    [description, guest, mode, target, translationWsId],
  );
  const [descView, setDescView] = useState<{ issueId: string; editing: boolean } | null>(null);
  if (descView && descView.issueId !== id) setDescView(null);
  const currentView = descView?.issueId === id ? descView : null;
  const descEditing = currentView?.editing ?? false;
  const descReadOnly = guest || (descCanPreviewTranslation && !descEditing);
  // Keep drafts and their autosave alive when a reader returns to preview.
  const mountDescEditor = !guest && (!descReadOnly || currentView !== null);

  return {
    titleTranslation,
    visibleTitle: titleTranslation.state.status === "ok" ? titleTranslation.state.translation : title,
    descCanPreviewTranslation,
    descEditing,
    descReadOnly,
    mountDescEditor,
    setDescriptionEditing: (editing: boolean) => setDescView({ issueId: id, editing }),
  };
}
