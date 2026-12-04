"use client";

import {
  defaultTranslationLanguage,
  TRANSLATION_LANGUAGES,
  TRANSLATION_MODES,
  useTranslationStore,
} from "@multica/core/translation";
import {
  DropdownMenuGroup,
  DropdownMenuLabel,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
} from "@multica/ui/components/ui/dropdown-menu";
import { Globe } from "@multica/ui/icons";
import { useTranslationCopy } from "./copy";

export function ContentTranslationMenu({ locale }: { locale: string }) {
  const copy = useTranslationCopy(locale);
  const mode = useTranslationStore((s) => s.mode);
  const target = useTranslationStore((s) => s.targetLanguage) ?? defaultTranslationLanguage(locale);
  const setMode = useTranslationStore((s) => s.setMode);
  const setTargetLanguage = useTranslationStore((s) => s.setTargetLanguage);
  return (
    <DropdownMenuSub>
      <DropdownMenuSubTrigger data-no-translate="true">
        <Globe />
        <span className="shrink-0">{copy.menu.label}</span>
        <span className="ml-auto min-w-0 truncate text-caption text-muted-foreground">{copy.languages[target]}</span>
      </DropdownMenuSubTrigger>
      <DropdownMenuSubContent className="w-56" data-no-translate="true">
        <DropdownMenuGroup>
          <DropdownMenuLabel>{copy.menu.target_language}</DropdownMenuLabel>
          <DropdownMenuRadioGroup value={target}>
            {TRANSLATION_LANGUAGES.map((value) => (
              <DropdownMenuRadioItem key={value} value={value} closeOnClick={false} onClick={() => setTargetLanguage(value)}>
                {copy.languages[value]}
              </DropdownMenuRadioItem>
            ))}
          </DropdownMenuRadioGroup>
        </DropdownMenuGroup>
        <DropdownMenuSeparator />
        <DropdownMenuGroup>
          <DropdownMenuLabel>{copy.menu.mode}</DropdownMenuLabel>
          <DropdownMenuRadioGroup value={mode}>
            {TRANSLATION_MODES.map((value) => (
              <DropdownMenuRadioItem key={value} value={value} closeOnClick={false} onClick={() => setMode(value)}>
                {copy.menu.modes[value]}
              </DropdownMenuRadioItem>
            ))}
          </DropdownMenuRadioGroup>
        </DropdownMenuGroup>
      </DropdownMenuSubContent>
    </DropdownMenuSub>
  );
}
