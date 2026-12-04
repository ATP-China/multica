"use client";

import { useEffect, useSyncExternalStore } from "react";
import { useWorkspaceSlug } from "@multica/core/paths";
import { getCurrentSlug, getCurrentWsId, subscribeToCurrentSlug } from "@multica/core/platform";
import {
  defaultTranslationLanguage,
  readCachedTranslation,
  translateContent,
  translationCacheKey,
  useTranslationStore,
  type TranslationLanguage,
} from "@multica/core/translation";
import { useT } from "../i18n";
import { shouldDomTranslate } from "./dom-filter";

const EXCLUDED_ATTRIBUTES = [
  "data-no-translate", "data-rich-content", "data-translated-content", "data-translation-control",
  "contenteditable", "hidden",
];
const SKIP_SELECTOR = [
  ...EXCLUDED_ATTRIBUTES.map((attribute) => `[${attribute}]`),
  "[translate='no']", "[data-slot='kbd']", ".ProseMirror", ".katex", "input", "textarea",
  "select", "option", "pre", "code", "kbd", "samp", "var", "svg", "script", "style", "noscript",
].join(",");

interface NodeState {
  original: string;
  translated: string | null;
  wsId: string;
  targetLanguage: TranslationLanguage;
  generation: number;
}

function isExcluded(node: Text): boolean {
  const parent = node.parentElement;
  return !parent || parent.isContentEditable || !!parent.closest(SKIP_SELECTOR);
}

function walkText(root: Node, visit: (node: Text) => void) {
  if (root instanceof Text) {
    visit(root);
    return;
  }
  const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
  for (let node = walker.nextNode(); node instanceof Text; node = walker.nextNode()) {
    visit(node);
  }
}

export function TranslationDomBridge({ renderedPathname }: { renderedPathname?: string | null }) {
  const slug = useWorkspaceSlug();
  const wsId = useSyncExternalStore(subscribeToCurrentSlug, getCurrentWsId, () => null);
  const { i18n } = useT();
  const mode = useTranslationStore((state) => state.mode);
  const targetLanguage = useTranslationStore((state) => state.targetLanguage) ??
    defaultTranslationLanguage(i18n?.resolvedLanguage ?? i18n?.language);
  const renderedSlug = renderedPathname?.split("/")[1];

  useEffect(() => {
    if (mode !== "auto" || !wsId || !slug || slug !== getCurrentSlug() ||
      (renderedSlug !== undefined && slug !== renderedSlug)) return;
    const root = document.body;
    const scope = { wsId, targetLanguage };
    const states = new WeakMap<Text, NodeState>();
    let generation = 0;
    let active = true;

    function isCurrent() {
      const settings = useTranslationStore.getState();
      return active && wsId === getCurrentWsId() && slug === getCurrentSlug() && settings.mode === "auto" &&
        targetLanguage === (settings.targetLanguage ??
          defaultTranslationLanguage(i18n?.resolvedLanguage ?? i18n?.language));
    }

    function restore(node: Text) {
      const state = states.get(node);
      if (state && node.data === state.translated) node.data = state.original;
      states.delete(node);
    }

    function refresh(node: Text) {
      if (!node.isConnected || !root.contains(node)) return;
      if (isExcluded(node)) {
        restore(node);
        return;
      }
      const state = states.get(node);
      const original = node.data;
      if (state?.translated === original) return;
      if (state?.original === original) {
        if (state.translated !== null) node.data = state.translated;
        return;
      }
      const content = original.trim();
      if (!shouldDomTranslate(content, targetLanguage)) {
        states.delete(node);
        return;
      }

      const requestGeneration = ++generation;
      states.set(node, { ...scope, original, translated: null, generation: requestGeneration });
      const apply = (translation: string) => {
        const current = states.get(node);
        if (!current || current.generation !== requestGeneration || current.wsId !== getCurrentWsId() ||
          current.targetLanguage !== targetLanguage || !isCurrent() || !node.isConnected ||
          !root.contains(node) || node.data !== original || isExcluded(node)) return;
        const leading = original.match(/^\s*/)?.[0] ?? "";
        const trailing = original.slice(leading.length + content.length);
        current.translated = leading + translation.trim() + trailing;
        if (node.data !== current.translated) node.data = current.translated;
      };
      const cached = readCachedTranslation(translationCacheKey(scope.wsId, targetLanguage, content, "plain"), content);
      if (cached) {
        if (cached.status === "ok") apply(cached.translation);
        return;
      }
      void translateContent({ ...scope, content, format: "plain" }).then((result) => {
        if (result.status === "ok") apply(result.translation);
      });
    }

    function restoreRemoved(records: MutationRecord[]) {
      for (const record of records) {
        for (const removed of record.removedNodes) {
          if (!root.contains(removed)) walkText(removed, restore);
        }
      }
    }

    const observer = new MutationObserver((records) => {
      restoreRemoved(records);
      if (!isCurrent()) return;
      for (const record of records) {
        if (record.type === "childList") {
          for (const added of record.addedNodes) walkText(added, refresh);
        } else {
          walkText(record.target, refresh);
        }
      }
    });
    observer.observe(root, {
      childList: true, subtree: true, characterData: true,
      attributeFilter: [...EXCLUDED_ATTRIBUTES, "translate", "data-slot"],
    });
    walkText(root, refresh);

    return () => {
      active = false;
      const pending = observer.takeRecords();
      observer.disconnect();
      restoreRemoved(pending);
      walkText(root, restore);
    };
  }, [i18n, mode, renderedSlug, slug, targetLanguage, wsId]);

  return null;
}
