import { act, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { DesktopOidcSsoButton } from "./oidc-sso-button";

const { desktop } = vi.hoisted(() => ({
  desktop: { apiUrl: "https://api.example.test", locale: "en" },
}));
vi.mock("@multica/core/api", () => ({ api: { getBaseUrl: () => desktop.apiUrl } }));
vi.mock("@multica/views/i18n", () => ({ useLocale: () => desktop.locale }));

afterEach(() => {
  desktop.locale = "en";
  vi.unstubAllGlobals();
});

async function renderStatus(response: Response | Error) {
  const fetch = vi.fn();
  if (response instanceof Error) fetch.mockRejectedValue(response);
  else fetch.mockResolvedValue(response);
  vi.stubGlobal("fetch", fetch);
  const startBrowserLogin = vi.fn().mockResolvedValue({ ok: true });
  vi.stubGlobal("desktopAPI", { startBrowserLogin });

  await act(async () => {
    render(<DesktopOidcSsoButton onLogin={() => void window.desktopAPI.startBrowserLogin()} />);
  });
  expect(fetch).toHaveBeenCalledWith(`${desktop.apiUrl}/auth/oidc/status`, {
    signal: expect.any(AbortSignal),
  });
  return startBrowserLogin;
}

describe("OIDC desktop sign-in", () => {
  it("opens the existing browser sign-in only when clicked", async () => {
    const startBrowserLogin = await renderStatus(Response.json({ enabled: true, provider_name: "Keycloak" }));
    const button = screen.getByRole("button", { name: "Sign in with Keycloak" });
    expect(startBrowserLogin).not.toHaveBeenCalled();
    fireEvent.click(button);
    expect(startBrowserLogin).toHaveBeenCalledTimes(1);
  });

  it.each([
    () => Response.json({ enabled: false }),
    () => Response.json(null),
    () => Response.json([{ enabled: true, provider_name: "Keycloak" }]),
    () => Response.json({ enabled: 1, provider_name: "Keycloak" }),
    () => Response.json({ enabled: true }),
    () => Response.json({ enabled: true, provider_name: 42 }),
    () => Response.json({ enabled: true, provider_name: " " }),
    () => new Response("invalid JSON"),
    () => new Response(null, { status: 404 }),
    () => new Error("offline"),
  ])("hides SSO when status is disabled or unavailable (%#)", async (response) => {
    const startBrowserLogin = await renderStatus(response());
    expect(screen.queryByRole("button")).not.toBeInTheDocument();
    expect(startBrowserLogin).not.toHaveBeenCalled();
  });

  it("labels the button in the current language", async () => {
    desktop.locale = "zh-Hans";
    await renderStatus(Response.json({ enabled: true, provider_name: "Keycloak" }));
    expect(screen.getByRole("button", { name: "使用 Keycloak 登录" })).toBeVisible();
  });
});
