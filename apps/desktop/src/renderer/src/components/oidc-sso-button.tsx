import { useEffect, useState } from "react";
import { api } from "@multica/core/api";
import { Button } from "@multica/ui/components/ui/button";
import { Shield } from "@multica/ui/icons";
import { useLocale } from "@multica/views/i18n";

function readProviderName(raw: unknown): string | null {
  if (typeof raw !== "object" || raw === null || Array.isArray(raw)) return null;
  if (!("enabled" in raw) || raw.enabled !== true) return null;
  if (!("provider_name" in raw) || typeof raw.provider_name !== "string") return null;
  return raw.provider_name.trim() || null;
}

export function DesktopOidcSsoButton({ onLogin }: { onLogin: () => void }) {
  const isChinese = /^zh(?:-|$)/i.test(useLocale());
  const [providerName, setProviderName] = useState<string | null>(null);

  useEffect(() => {
    const controller = new AbortController();
    void (async () => {
      try {
        const response = await fetch(`${api.getBaseUrl()}/auth/oidc/status`, {
          signal: controller.signal,
        });
        if (!response.ok) return;
        const raw: unknown = await response.json();
        if (!controller.signal.aborted) setProviderName(readProviderName(raw));
      } catch {
        // An unavailable status endpoint leaves email sign-in usable.
      }
    })();
    return () => controller.abort();
  }, []);

  if (!providerName) return null;

  return (
    <Button type="button" variant="outline" className="w-full" size="lg" onClick={onLogin}>
      <Shield />
      {isChinese ? `使用 ${providerName} 登录` : `Sign in with ${providerName}`}
    </Button>
  );
}
