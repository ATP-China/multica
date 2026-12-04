import { act, cleanup, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ApiClient, setApiInstance } from "@multica/core/api";
import { WorkspaceSlugProvider } from "@multica/core/paths";
import { setCurrentWorkspace } from "@multica/core/platform";
import { useTranslationStore } from "@multica/core/translation";
import type { ReactNode } from "react";
import { renderWithI18n } from "../test/i18n";
import { TranslationDomBridge } from "./dom-bridge";

const source = "方案评审";
const english = "Design review";
const turkish = "Tasarım incelemesi";
const fetchMock = vi.fn<typeof fetch>();
let workspace = "";
let nextWorkspace = 0;

function response(init: RequestInit | undefined, translation: string) {
  const { items }: { items: { id: string }[] } = JSON.parse(String(init?.body));
  return Response.json({ items: items.map(({ id }) => ({
    id, status: "ok", translation, sourceLanguage: "zh", cached: false,
  })) });
}

function holdNextBatch() {
  const pending = Promise.withResolvers<Response>();
  let request: RequestInit | undefined;
  fetchMock.mockImplementationOnce((_url, init) => {
    request = init;
    return pending.promise;
  });
  return async (text: string) => {
    await act(async () => pending.resolve(response(request, text)));
  };
}

function page(children: ReactNode, { slug = "acme", renderedPathname, showBridge = true }: {
  slug?: string;
  renderedPathname?: string;
  showBridge?: boolean;
} = {}) {
  return (
    <WorkspaceSlugProvider slug={slug}>
      {showBridge && <TranslationDomBridge renderedPathname={renderedPathname} />}
      {children}
    </WorkspaceSlugProvider>
  );
}

async function flushBatch() {
  await act(() => vi.advanceTimersByTimeAsync(45));
}

beforeEach(() => {
  vi.useFakeTimers();
  workspace = `ws-${++nextWorkspace}`;
  setApiInstance(new ApiClient(""));
  setCurrentWorkspace("acme", workspace);
  useTranslationStore.setState({ mode: "auto", targetLanguage: "en" });
  fetchMock.mockReset().mockImplementation(async (_url, init) => response(init, ` ${english} `));
  vi.stubGlobal("fetch", fetchMock);
});

afterEach(() => {
  cleanup();
  setCurrentWorkspace(null, null);
  useTranslationStore.setState({ mode: "auto", targetLanguage: null });
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  vi.useRealTimers();
});

describe("TranslationDomBridge", () => {
  it("translates a read-only text node in place and preserves whitespace, siblings and title", async () => {
    renderWithI18n(page(<div data-testid="card" title="Existing title">{` \t${source}\n `}<strong>WIP</strong></div>));
    const card = screen.getByTestId("card");
    const node = card.firstChild;
    const sibling = card.lastChild;
    await flushBatch();

    expect(node?.nodeValue).toBe(` \t${english}\n `);
    expect(card.firstChild).toBe(node);
    expect(card.lastChild).toBe(sibling);
    expect(card.childNodes).toHaveLength(2);
    expect(card.title).toBe("Existing title");
    expect(fetchMock).toHaveBeenCalledTimes(1);
    const [url, init] = fetchMock.mock.lastCall ?? [];
    expect(url).toBe("/api/atp-translate/v1/translations/batch");
    expect(init?.headers).toMatchObject({ "X-Workspace-ID": workspace });
    expect(JSON.parse(String(init?.body))).toMatchObject({
      targetLanguage: "en", mode: "content", items: [{ content: source, format: "plain" }],
    });
  });

  it("excludes editing, code, math, keyboard shortcuts and React translation regions", async () => {
    renderWithI18n(page(
      <div data-testid="protected">
        <div contentEditable suppressContentEditableWarning><span>{source}</span></div>
        <div className="ProseMirror"><p>{source}</p></div>
        <input defaultValue={source} />
        <textarea defaultValue={source} />
        <select defaultValue="custom"><option value="custom">{source}</option></select>
        <pre>{source}</pre>
        <code>{source}</code>
        <kbd>{source}</kbd>
        <samp>{source}</samp>
        <var>{source}</var>
        <div className="katex">{source}</div>
        <svg><text>{source}</text></svg>
        <span data-slot="kbd">{source}</span>
        <div data-rich-content><span>{source}</span></div>
        <span data-no-translate="true">{source}</span>
        <span data-translated-content="true">{source}</span>
        <span data-translation-control>{source}</span>
        <span translate="no">{source}</span>
      </div>,
    ));
    const protectedArea = screen.getByTestId("protected");
    const before = protectedArea.innerHTML;
    await flushBatch();
    expect(protectedArea.innerHTML).toBe(before);
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it("translates newly added rows and refills a React rewrite inside the observer tick", async () => {
    function rows(text?: string) {
      return page(<div>{text && <p data-testid="row">{text}<span>ATP-13</span></p>}</div>);
    }
    const { rerender } = renderWithI18n(rows());
    rerender(rows(source));
    await act(async () => {});
    await flushBatch();
    const row = screen.getByTestId("row");
    expect(row.firstChild?.nodeValue).toBe(english);

    rerender(rows("Work"));
    expect(row.firstChild?.nodeValue).toBe("Work");
    rerender(rows(source));
    await act(async () => {});
    expect(row.firstChild?.nodeValue).toBe(english);
    await flushBatch();
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });

  it.each(["off", "manual"] as const)("restores the original in place when switched to %s", async (mode) => {
    renderWithI18n(page(<p>{source}</p>));
    await flushBatch();
    const node = screen.getByText(english).firstChild;
    act(() => useTranslationStore.getState().setMode(mode));
    expect(node?.nodeValue).toBe(source);
    await flushBatch();
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });

  it("restores removed and still-mounted nodes before losing their translation state", async () => {
    const content = <div><p data-testid="removed">{source}</p><span data-testid="mounted">{source}</span></div>;
    const { rerender } = renderWithI18n(page(content));
    await flushBatch();
    const removed = screen.getByTestId("removed");
    const mounted = screen.getByTestId("mounted");
    expect(removed.textContent).toBe(english);
    expect(mounted.textContent).toBe(english);
    removed.remove();
    rerender(page(content, { showBridge: false }));
    expect(removed.textContent).toBe(source);
    expect(mounted.textContent).toBe(source);
  });

  it("leaves a node in its original form when the existing region becomes editable", async () => {
    const { rerender } = renderWithI18n(page(<div>{source}</div>));
    await flushBatch();
    const node = screen.getByText(english).firstChild;
    rerender(page(<div contentEditable suppressContentEditableWarning>{source}</div>));
    await act(async () => {});
    expect(node?.nodeValue).toBe(source);
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });

  it.each(["target language", "workspace", "source text"] as const)("discards a stale response after the %s changes", async (change) => {
    const resolveOld = holdNextBatch();
    let text = source;
    const card = () => <p data-testid="card">{text}</p>;
    const { rerender } = renderWithI18n(page(card()));
    await flushBatch();

    const resolveNew = holdNextBatch();
    if (change === "target language") {
      act(() => useTranslationStore.getState().setTargetLanguage("tr"));
    } else if (change === "workspace") {
      await act(async () => {
        setCurrentWorkspace("other", `${workspace}-other`);
        rerender(page(card(), { slug: "other" }));
      });
    } else {
      text = "开发中";
      rerender(page(card()));
      await act(async () => {});
    }
    await flushBatch();
    expect(fetchMock).toHaveBeenCalledTimes(2);
    await resolveOld("Stale translation");
    expect(screen.getByTestId("card").textContent).toBe(text);
    await resolveNew(change === "target language" ? turkish : english);
    expect(screen.getByTestId("card").textContent).toBe(change === "target language" ? turkish : english);
  });

  it.each(["missing workspace ID", "different route", "outgoing desktop page"] as const)(
    "does not scan with a %s", async (condition) => {
      if (condition === "missing workspace ID") setCurrentWorkspace("acme", null);
      const observe = vi.spyOn(MutationObserver.prototype, "observe");
      renderWithI18n(page(<p>{source}</p>, {
        slug: condition === "different route" ? "other" : "acme",
        renderedPathname: condition === "outgoing desktop page" ? "/previous/issues" : undefined,
      }));
      await flushBatch();
      expect(screen.getByText(source)).toBeInTheDocument();
      expect(observe).not.toHaveBeenCalled();
      expect(fetchMock).not.toHaveBeenCalled();
    },
  );
});
