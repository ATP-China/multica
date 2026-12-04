import { act, fireEvent, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ApiClient, setApiInstance } from "@multica/core/api";
import { WorkspaceSlugProvider } from "@multica/core/paths";
import { setCurrentWorkspace } from "@multica/core/platform";
import { useTranslationStore } from "@multica/core/translation";
import { renderWithI18n } from "../test/i18n";
import { RichContent, type RichContentProps } from "../rich-content/rich-content";

const fetchMock = vi.fn<typeof fetch>();
let workspaceIndex = 0;
const original = "**Merhaba** dünya!";

function itemResponse(init?: RequestInit) {
  const { items }: { items: { id: string }[] } = JSON.parse(String(init?.body));
  return Response.json({ items: items.map(({ id }) => ({
    id, status: "ok", translation: "**Hello** world!", sourceLanguage: "tr", cached: false,
  })) });
}

function inWorkspace(props: RichContentProps) {
  return (
    <WorkspaceSlugProvider slug="test">
      <RichContent {...props} />
    </WorkspaceSlugProvider>
  );
}

beforeEach(() => {
  setApiInstance(new ApiClient(""));
  setCurrentWorkspace("test", `ws-${++workspaceIndex}`);
  useTranslationStore.setState({ mode: "auto", targetLanguage: null });
  fetchMock.mockReset().mockImplementation(async (_url, init) => itemResponse(init));
  vi.stubGlobal("fetch", fetchMock);
});

afterEach(() => {
  setCurrentWorkspace(null, null);
  useTranslationStore.setState({ mode: "auto", targetLanguage: null });
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

describe("RichContent reading translation", () => {
  it("puts loading, translated and retry controls before a long reply", async () => {
    vi.useFakeTimers();
    fetchMock.mockRejectedValueOnce(new TypeError("service offline"));
    const longReply = `${original}\n\n${"Bu sorun için yeni bir açıklama var. ".repeat(150)}`;
    const { container } = renderWithI18n(inWorkspace({ content: longReply }));
    const expectAtTop = (name: string) => {
      const control = screen.getByRole("button", { name }).closest("[data-translation-control]");
      expect(control).toHaveAttribute("data-find-ignore");
      expect(container.querySelector("[data-rich-content]")?.firstElementChild).toBe(control);
    };

    expectAtTop("Translating...");
    await act(() => vi.advanceTimersByTimeAsync(40));
    expectAtTop("Translation failed (network_error). Retry");
    fireEvent.click(screen.getByRole("button", { name: "Translation failed (network_error). Retry" }));
    await act(() => vi.advanceTimersByTimeAsync(40));
    expectAtTop("Show original");
  });

  it("translates on click in manual mode, swaps Markdown in place, and toggles without another request", async () => {
    useTranslationStore.setState({ mode: "manual" });
    const { container } = renderWithI18n(inWorkspace({ content: original }));
    const body = container.querySelector("[data-rich-content]");
    expect(screen.getByText("Merhaba").tagName).toBe("STRONG");
    expect(body).not.toHaveAttribute("data-translated-content");
    expect(fetchMock).not.toHaveBeenCalled();

    const translate = screen.getByRole("button", { name: "Translate" });
    expect(translate.closest("[data-translation-control]")).toHaveAttribute("data-find-ignore");
    expect(translate.querySelector("svg")).toBeInTheDocument();
    fireEvent.click(translate);
    expect(screen.getByRole("button", { name: "Translating..." })).toHaveAttribute("aria-disabled", "true");
    expect(screen.getByText("Merhaba")).toBeInTheDocument();

    const showOriginal = await screen.findByRole("button", { name: "Show original" });
    expect(screen.getByText("Hello").tagName).toBe("STRONG");
    expect(screen.getByText("Translated from Turkish")).toBeInTheDocument();
    expect(body).toHaveAttribute("data-translated-content", "true");

    fireEvent.click(showOriginal);
    expect(screen.getByText("Merhaba")).toBeInTheDocument();
    expect(body).not.toHaveAttribute("data-translated-content");
    expect(fetchMock).toHaveBeenCalledTimes(1);
    fireEvent.click(screen.getByRole("button", { name: "Translate" }));
    await screen.findByRole("button", { name: "Show original" });
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });

  it("automatically translates settled content by default and respects showing its original", async () => {
    const { rerender } = renderWithI18n(inWorkspace({ content: original }));
    const showOriginal = await screen.findByRole("button", { name: "Show original" });
    fireEvent.click(showOriginal);

    rerender(inWorkspace({ content: original, density: "compact" }));
    expect(screen.getByText("Merhaba")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Translate" })).toBeInTheDocument();
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });

  it("waits for the stream to settle before requesting a translation", async () => {
    vi.useFakeTimers();
    useTranslationStore.setState({ mode: "auto" });
    const { container, rerender } = renderWithI18n(inWorkspace({ content: original, phase: "streaming" }));
    await act(() => vi.advanceTimersByTimeAsync(80));
    expect(fetchMock).not.toHaveBeenCalled();
    expect(container.querySelector("[data-translation-control]")).toBeNull();
    expect(screen.getByText("Merhaba")).toBeInTheDocument();

    rerender(inWorkspace({ content: original, phase: "settled" }));
    await act(() => vi.advanceTimersByTimeAsync(80));
    expect(screen.getByRole("button", { name: "Show original" })).toBeInTheDocument();
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });

  it("leaves the original visible when the service fails and lets the reader retry", async () => {
    fetchMock.mockImplementationOnce(async (_url, init) => {
      const { items }: { items: { id: string }[] } = JSON.parse(String(init?.body));
      return Response.json({ items: items.map(({ id }) => ({ id, status: "error", error: "placeholder_mismatch" })) });
    });
    const { container } = renderWithI18n(inWorkspace({ content: original }));
    const retry = await screen.findByRole("button", { name: "Translation failed (placeholder_mismatch). Retry" });
    expect(retry).toHaveAttribute("title", "placeholder_mismatch");
    expect(screen.getByText("Merhaba")).toBeInTheDocument();
    expect(container.querySelector("[data-translated-content]")).toBeNull();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();

    fireEvent.click(retry);
    await screen.findByRole("button", { name: "Show original" });
    expect(fetchMock).toHaveBeenCalledTimes(2);
  });

  it("keeps the same DOM for target-language content and omits controls outside a workspace context", async () => {
    vi.useFakeTimers();
    const english = "**Hello** world! The update is ready.";
    const { container, rerender } = renderWithI18n(<RichContent content={english} />);
    const baseline = container.innerHTML;
    rerender(inWorkspace({ content: english }));
    expect(container.innerHTML).toBe(baseline);

    rerender(<RichContent content={original} />);
    await act(() => vi.advanceTimersByTimeAsync(80));
    expect(container.querySelector("[data-translation-control]")).toBeNull();
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it("hides the translated copy and disables controls when translation is switched off", async () => {
    const { container } = renderWithI18n(inWorkspace({ content: original }));
    await screen.findByRole("button", { name: "Show original" });
    act(() => useTranslationStore.getState().setMode("off"));
    expect(screen.getByText("Merhaba")).toBeInTheDocument();
    expect(container.querySelector("[data-translation-control], [data-translated-content]")).toBeNull();
  });
});
