"use client";

import { useSyncExternalStore } from "react";
import { useWorkspaceSlug } from "@multica/core/paths";
import { getCurrentSlug, getCurrentWsId, subscribeToCurrentSlug } from "@multica/core/platform";

export function useWorkspaceTranslationId(): string | null {
  const slug = useWorkspaceSlug();
  const wsId = useSyncExternalStore(subscribeToCurrentSlug, getCurrentWsId, () => null);
  return slug && slug === getCurrentSlug() ? wsId : null;
}
