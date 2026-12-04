// @vitest-environment node
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ApiClient, setApiInstance } from "../api";
import { setCurrentWorkspace } from "../platform/workspace-storage";
import { clearTranslationSession, translateContent } from "./client";
import type { BatchRequest } from "./types";

const api = new ApiClient("https://multica.test");
const fetchMock = vi.fn<typeof fetch>();
const url = "https://multica.test/api/atp-translate/v1/translations/batch";
const first = { wsId: "ws-one", targetLanguage: "en", content: "**Merhaba**" } as const;

function batch(init?: RequestInit): BatchRequest {
  return JSON.parse(String(init?.body));
}

function result(id: string, translation = "Hello") {
  return { id, status: "ok", translation, sourceLanguage: "tr", cached: true };
}

function translatedResponse(init?: RequestInit) {
  return Response.json({ items: batch(init).items.map(({ id }) => result(id)) });
}

beforeEach(() => {
  vi.useFakeTimers();
  setApiInstance(api);
  api.setToken(null);
  setCurrentWorkspace("one", "ws-one");
  clearTranslationSession();
  fetchMock.mockReset().mockImplementation(async (_url, init) => translatedResponse(init));
  vi.stubGlobal("fetch", fetchMock);
});

afterEach(async () => {
  clearTranslationSession();
  await vi.runOnlyPendingTimersAsync();
  setCurrentWorkspace(null, null);
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  vi.useRealTimers();
});

describe("batch translation client", () => {
  it("batches Markdown with the Web session and deduplicates while the request is in flight", async () => {
    let respond: (response: Response) => void = () => {};
    fetchMock.mockImplementationOnce(() => new Promise((resolve) => { respond = resolve; }));
    const one = translateContent(first);
    const two = translateContent({ ...first, content: "Günaydın" });
    const duplicate = translateContent(first);
    expect(fetchMock).not.toHaveBeenCalled();
    await vi.advanceTimersByTimeAsync(40);

    expect(fetchMock).toHaveBeenCalledTimes(1);
    const [requestUrl, init] = fetchMock.mock.calls[0]!;
    expect(requestUrl).toBe(url);
    expect(init).toMatchObject({
      method: "POST", credentials: "include",
      headers: { "Content-Type": "application/json", "X-Workspace-ID": "ws-one" },
    });
    expect(new Headers(init?.headers).has("Authorization")).toBe(false);
    expect(batch(init)).toEqual({
      targetLanguage: "en", mode: "content", items: [
        { id: expect.any(String), content: "**Merhaba**", format: "markdown" },
        { id: expect.any(String), content: "Günaydın", format: "markdown" },
      ],
    });
    const duringRequest = translateContent(first);
    respond(translatedResponse(init));
    for (const request of [one, two, duplicate, duringRequest]) {
      await expect(request).resolves.toEqual({ status: "ok", translation: "Hello", sourceLanguage: "tr", cached: true });
    }
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });

  it("sends Desktop auth and caps every batch at 50 items", async () => {
    api.setToken("desktop-token");
    const requests = Array.from({ length: 51 }, (_, i) => translateContent({ ...first, content: `Merhaba ${i}` }));
    await vi.advanceTimersByTimeAsync(40);
    expect((await Promise.all(requests)).every(({ status }) => status === "ok")).toBe(true);
    expect(fetchMock.mock.calls.map(([, init]) => batch(init).items.length)).toEqual([50, 1]);
    for (const [, init] of fetchMock.mock.calls) {
      expect(new Headers(init?.headers).get("Authorization")).toBe("Bearer desktop-token");
      expect(init?.credentials).toBeUndefined();
    }
  });

  it("batches both formats together and keeps in-flight and cached results separate", async () => {
    fetchMock.mockImplementationOnce(async (_url, init) => Response.json({
      items: batch(init).items.map(({ id, format }) => result(id, format === "plain" ? "Literal **Hello**" : "**Hello**")),
    }));
    const plain = { ...first, format: "plain" } as const;
    const requests = [translateContent(first), translateContent(plain), translateContent(plain)];
    await vi.advanceTimersByTimeAsync(40);

    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(batch(fetchMock.mock.calls[0]?.[1]).items).toMatchObject([
      { content: first.content, format: "markdown" },
      { content: first.content, format: "plain" },
    ]);
    expect(await Promise.all(requests)).toMatchObject([
      { translation: "**Hello**" },
      { translation: "Literal **Hello**" },
      { translation: "Literal **Hello**" },
    ]);
    await expect(translateContent(first)).resolves.toMatchObject({ translation: "**Hello**" });
    await expect(translateContent(plain)).resolves.toMatchObject({ translation: "Literal **Hello**" });
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });

  it.each([
    ["empty", "", "empty_content"],
    ["over 30,000 characters", "x".repeat(30_001), "content_too_long"],
  ])("rejects %s content without sending a request", async (_label, content, error) => {
    const request = translateContent({ ...first, content });
    await vi.advanceTimersByTimeAsync(40);
    await expect(request).resolves.toEqual({ status: "error", error });
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it.each([
    { lengths: [30_000, 30_000, 5], batchLengths: [[5], [30_000, 30_000]] },
    { lengths: [30_000, 25_000, 10_000, 5], batchLengths: [[5], [30_000, 25_000], [10_000]] },
  ])("splits short/long lanes and character budgets concurrently ($lengths)", async ({ lengths, batchLengths }) => {
    let respond: () => void = () => {};
    fetchMock.mockImplementationOnce((_url, init) => new Promise((resolve) => {
      respond = () => resolve(translatedResponse(init));
    }));
    const requests = lengths.map((length, index) =>
      translateContent({ ...first, content: String(index).repeat(length) }),
    );
    await vi.advanceTimersByTimeAsync(40);

    expect(fetchMock.mock.calls.map(([, init]) => batch(init).items.map(({ content }) => content.length)))
      .toEqual(batchLengths);
    respond();
    for (const request of requests) {
      await expect(request).resolves.toMatchObject({ status: "ok" });
    }
  });

  it("keeps valid siblings when responses include malformed, failed, missing, or skipped items", async () => {
    fetchMock.mockImplementationOnce(async (_url, init) => {
      const [ok, malformed, failed, skipped] = batch(init).items;
      return Response.json({ items: [
        result(ok!.id),
        { ...result(malformed!.id), translation: 10 },
        { id: failed!.id, status: "error", error: "upstream_timeout" },
        { ...result(skipped!.id), status: "skipped", translation: skipped!.content, cached: false },
      ] });
    });
    const requests = ["Merhaba", "Günaydın", "Teşekkürler", "Hello", "Hoşça kal"].map((content) =>
      translateContent({ ...first, content }),
    );
    await vi.advanceTimersByTimeAsync(40);
    const settled = await Promise.all(requests);
    expect(settled.map(({ status }) => status)).toEqual(["ok", "error", "error", "skipped", "error"]);
    expect(settled[2]).toEqual({ status: "error", error: "upstream_timeout" });
    expect(settled[4]).toEqual({ status: "error", error: "missing_item" });
  });

  it.each([404, 502, 503])("falls back when the optional endpoint returns %s", async (status) => {
    fetchMock.mockResolvedValueOnce(new Response(null, { status }));
    const request = translateContent(first);
    await vi.advanceTimersByTimeAsync(40);
    await expect(request).resolves.toEqual({ status: "error", error: `http_${status}` });
  });

  it("includes JSON error codes from non-2xx HTTP responses", async () => {
    fetchMock.mockResolvedValueOnce(Response.json({ error: "rate_limited" }, { status: 429 }));
    const request = translateContent(first);
    await vi.advanceTimersByTimeAsync(40);
    await expect(request).resolves.toEqual({ status: "error", error: "http_429:rate_limited" });
  });

  it("falls back for malformed envelopes and network errors and can retry", async () => {
    fetchMock.mockRejectedValueOnce(new TypeError("network unavailable"))
      .mockResolvedValueOnce(Response.json({ items: { unexpected: true } }));
    for (const status of ["error", "error", "ok"]) {
      const request = translateContent(first);
      await vi.advanceTimersByTimeAsync(40);
      await expect(request).resolves.toMatchObject({ status });
    }
    expect(fetchMock).toHaveBeenCalledTimes(3);
  });

  it("keeps the request open until the 30-second deadline and falls back on abort", async () => {
    const timeout = new AbortController();
    vi.spyOn(AbortSignal, "timeout").mockImplementationOnce((ms) => {
      setTimeout(() => timeout.abort(new DOMException("Translation timed out", "TimeoutError")), ms);
      return timeout.signal;
    });
    fetchMock.mockImplementationOnce((_url, init) => new Promise((_resolve, reject) => {
      init?.signal?.addEventListener("abort", () => reject(init.signal?.reason), { once: true });
    }));
    const request = translateContent(first);
    await vi.advanceTimersByTimeAsync(40);
    await vi.advanceTimersByTimeAsync(29_999);
    expect(fetchMock.mock.calls[0]?.[1]?.signal?.aborted).toBe(false);
    await vi.advanceTimersByTimeAsync(1);
    await expect(request).resolves.toEqual({ status: "error", error: "client_timeout" });
  });

  it("reuses only cached results for the current workspace and target language", async () => {
    const initial = translateContent(first);
    await vi.advanceTimersByTimeAsync(40);
    await expect(translateContent(first)).resolves.toEqual(await initial);
    expect(fetchMock).toHaveBeenCalledTimes(1);

    const otherTarget = translateContent({ ...first, targetLanguage: "zh-Hans" });
    await vi.advanceTimersByTimeAsync(40);
    await expect(otherTarget).resolves.toMatchObject({ status: "ok" });
    setCurrentWorkspace("two", "ws-two");
    await expect(translateContent(first)).resolves.toEqual({ status: "error", error: "workspace_changed" });
    const otherWorkspace = translateContent({ ...first, wsId: "ws-two" });
    await vi.advanceTimersByTimeAsync(40);
    await expect(otherWorkspace).resolves.toMatchObject({ status: "ok" });
    expect(fetchMock.mock.calls.map(([, init]) => [
      new Headers(init?.headers).get("X-Workspace-ID"), batch(init).targetLanguage,
    ])).toEqual([["ws-one", "en"], ["ws-one", "zh-Hans"], ["ws-two", "en"]]);
  });

  it("evicts the least recently used translation when the cache passes 500 entries", async () => {
    const inputs = Array.from({ length: 501 }, (_, i) => ({ ...first, content: `Merhaba ${i}` }));
    const initial = inputs.slice(0, 500).map(translateContent);
    await vi.advanceTimersByTimeAsync(40);
    await Promise.all(initial);
    await translateContent(inputs[0]!);
    const newest = translateContent(inputs[500]!);
    await vi.advanceTimersByTimeAsync(40);
    await newest;
    fetchMock.mockClear();
    await translateContent(inputs[0]!);
    expect(fetchMock).not.toHaveBeenCalled();
    const evicted = translateContent(inputs[1]!);
    await vi.advanceTimersByTimeAsync(40);
    await evicted;
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });

  it("drops queued work on a workspace switch and rejects results from an ended session", async () => {
    const stale = translateContent(first);
    setCurrentWorkspace("two", "ws-two");
    await vi.advanceTimersByTimeAsync(40);
    await expect(stale).resolves.toEqual({ status: "error", error: "workspace_changed" });
    expect(fetchMock).not.toHaveBeenCalled();

    setCurrentWorkspace("one", "ws-one");
    const cached = translateContent(first);
    await vi.advanceTimersByTimeAsync(40);
    await cached;
    let respond: (response: Response) => void = () => {};
    let requestInit: RequestInit | undefined;
    fetchMock.mockImplementationOnce((_url, init) => {
      requestInit = init;
      return new Promise((resolve) => { respond = resolve; });
    });
    const second = { ...first, content: "Günaydın" };
    const beforeLogout = translateContent(second);
    await vi.advanceTimersByTimeAsync(40);
    clearTranslationSession();
    expect(requestInit?.signal?.aborted).toBe(true);
    respond(translatedResponse(requestInit));
    await expect(beforeLogout).resolves.toEqual({ status: "error", error: "aborted" });

    const nextSession = [translateContent(first), translateContent(second)];
    await vi.advanceTimersByTimeAsync(40);
    await Promise.all(nextSession);
    expect(batch(fetchMock.mock.calls.at(-1)?.[1]).items.map(({ content }) => content)).toEqual([first.content, second.content]);
  });
});
