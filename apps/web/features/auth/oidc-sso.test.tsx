import { act, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { OidcSsoSection } from "./oidc-sso";

const { locale } = vi.hoisted(() => ({ locale: { value: "en" } }));
vi.mock("@multica/views/i18n", () => ({ useLocale: () => locale.value }));
vi.mock("next/navigation", () => ({
  useSearchParams: () => new URLSearchParams(window.location.search),
}));

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  window.history.replaceState(null, "", "/");
  locale.value = "en";
});

async function renderStatus(response: Response | Error, canStartFeishuLogin = false) {
  const fetch = vi.fn();
  if (response instanceof Error) fetch.mockRejectedValue(response);
  else fetch.mockResolvedValue(response);
  vi.stubGlobal("fetch", fetch);

  await act(async () => {
    render(<OidcSsoSection canStartFeishuLogin={canStartFeishuLogin} />);
  });
  expect(fetch).toHaveBeenCalledWith("/auth/oidc/status", {
    signal: expect.any(AbortSignal),
  });
}

describe("OIDC web sign-in", () => {
  it("uses a normal navigation that forwards the original login query", async () => {
    const search = "?next=%2Fteam%2Fissues%3Fview%3Dall&platform=desktop&desktop_nonce=one&cli_callback=http%3a%2f%2flocalhost%3a4200%2fcallback&cli_state=a%20b";
    window.history.replaceState(null, "", "/login" + search);
    await renderStatus(Response.json({ enabled: true, provider_name: "Keycloak" }));
    const link = screen.getByRole<HTMLAnchorElement>("link", { name: "internal sso login" });
    const target = new URL(link.href);
    expect(target.pathname).toBe("/auth/oidc/login");
    expect(Array.from(target.searchParams)).toEqual(Array.from(new URLSearchParams(search)));
  });

  const feishuUserAgent = "Chrome/147.0.7727.149 Safari/537.36 Lark/8.9.13 Electron/Native WebApp/appCenter";

  it.each([
    {
      name: "the Feishu workbench",
      userAgent: feishuUserAgent,
      entry: "?entry=feishu&next=%2Fteam%2Fissues",
      allowed: true,
      enabled: true,
      starts: true,
    },
    {
      name: "the same link in Chrome",
      userAgent: "Chrome/147.0.7727.149 Safari/537.36",
      entry: "?entry=feishu",
      allowed: true,
      enabled: true,
      starts: false,
    },
    {
      name: "the regular login page in Feishu",
      userAgent: feishuUserAgent,
      entry: "",
      allowed: true,
      enabled: true,
      starts: false,
    },
    {
      name: "an existing Multica session",
      userAgent: feishuUserAgent,
      entry: "?entry=feishu",
      allowed: false,
      enabled: true,
      starts: false,
    },
    {
      name: "an authentication failure",
      userAgent: feishuUserAgent,
      entry: "?entry=feishu&sso_error=login_failed",
      allowed: true,
      enabled: true,
      starts: false,
    },
    {
      name: "SSO disabled",
      userAgent: feishuUserAgent,
      entry: "?entry=feishu",
      allowed: true,
      enabled: false,
      starts: false,
    },
  ])("only starts eligible Feishu workbench sign-in ($name)", async ({ userAgent, entry, allowed, enabled, starts }) => {
    window.history.replaceState(null, "", "/login" + entry);
    vi.spyOn(navigator, "userAgent", "get").mockReturnValue(userAgent);
    const replace = vi.fn();
    vi.stubGlobal("location", { search: window.location.search, replace });
    await renderStatus(Response.json({ enabled, feishu_login_enabled: enabled }), allowed);

    if (starts) {
      expect(replace).toHaveBeenCalledExactlyOnceWith("/auth/oidc/login?entry=feishu&next=%2Fteam%2Fissues");
    } else {
      expect(replace).not.toHaveBeenCalled();
    }
    if (enabled) {
      const manualLink = screen.getByRole<HTMLAnchorElement>("link", { name: "internal sso login" });
      expect(new URL(manualLink.href).searchParams.has("entry")).toBe(false);
    }
  });

  it("keeps the pilot inactive when the existing backend only reports manual SSO", async () => {
    window.history.replaceState(null, "", "/login?entry=feishu");
    vi.spyOn(navigator, "userAgent", "get").mockReturnValue(feishuUserAgent);
    const replace = vi.fn();
    vi.stubGlobal("location", { replace });
    await renderStatus(Response.json({ enabled: true }), true);
    expect(replace).not.toHaveBeenCalled();
    expect(screen.getByRole("link", { name: "internal sso login" })).toBeVisible();
  });

  it.each([
    () => Response.json({ enabled: false }),
    () => Response.json({ enabled: "true", provider_name: "Keycloak" }),
    () => Response.json({ enabled: true, provider_name: [] }),
    () => new Response("invalid JSON"),
    () => new Response(null, { status: 404 }),
    () => new Error("offline"),
  ])("hides SSO when status is disabled or unavailable (%#)", async (response) => {
    await renderStatus(response());
    expect(screen.queryByRole("link")).not.toBeInTheDocument();
  });

  it("shows the failure even when provider status is unavailable", async () => {
    window.history.replaceState(null, "", "/login?sso_error=access_denied");
    await renderStatus(Response.json({ enabled: false }));
    expect(screen.getByRole("alert")).toHaveTextContent("SSO sign-in was canceled or denied.");
  });

  it("uses Chinese with an accessible error and a retry link", async () => {
    locale.value = "zh-Hans";
    window.history.replaceState(null, "", "/login?sso_error=email_unverified");
    await renderStatus(Response.json({ enabled: true, provider_name: "Keycloak" }));
    expect(screen.getByRole("alert")).toHaveTextContent("请先在单点登录服务中验证邮箱。");
    expect(screen.getByRole("link", { name: "内部 SSO 登录" })).toBeVisible();
  });

  it("uses a safe message for an unknown error", async () => {
    window.history.replaceState(null, "", "/login?sso_error=__proto__");
    await renderStatus(Response.json({ enabled: false }));
    expect(screen.getByRole("alert")).toHaveTextContent("SSO sign-in failed. Try again.");
  });
});
