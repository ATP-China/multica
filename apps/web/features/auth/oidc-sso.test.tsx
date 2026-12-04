import { act, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { OidcSsoSection } from "./oidc-sso";

const { locale } = vi.hoisted(() => ({ locale: { value: "en" } }));
vi.mock("@multica/views/i18n", () => ({ useLocale: () => locale.value }));
vi.mock("next/navigation", () => ({
  useSearchParams: () => new URLSearchParams(window.location.search),
}));

afterEach(() => {
  window.history.replaceState(null, "", "/");
  locale.value = "en";
  vi.unstubAllGlobals();
});

async function renderStatus(response: Response | Error) {
  const fetch = vi.fn();
  if (response instanceof Error) fetch.mockRejectedValue(response);
  else fetch.mockResolvedValue(response);
  vi.stubGlobal("fetch", fetch);

  await act(async () => {
    render(<OidcSsoSection />);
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
    expect(screen.getByRole("link", { name: "Sign in with Keycloak" }))
      .toHaveAttribute("href", "/auth/oidc/login" + search);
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
    expect(screen.getByRole("link", { name: "使用 Keycloak 登录" })).toBeVisible();
  });

  it("uses a safe message for an unknown error", async () => {
    window.history.replaceState(null, "", "/login?sso_error=__proto__");
    await renderStatus(Response.json({ enabled: false }));
    expect(screen.getByRole("alert")).toHaveTextContent("SSO sign-in failed. Try again.");
  });
});
