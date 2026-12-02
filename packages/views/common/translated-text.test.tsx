import { act, cleanup, render } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ApiClient, setApiInstance } from "@multica/core/api";
import { WorkspaceSlugProvider } from "@multica/core/paths";
import { setCurrentWorkspace } from "@multica/core/platform";
import { useTranslationStore } from "@multica/core/translation";
import { TranslatedText } from "./translated-text";

const fetchMock = vi.fn<typeof fetch>();
const workspaceId = "translation-workspace";
const workspaceSlug = "translation-test";

function requestBody(init?: RequestInit): {
  targetLanguage: string;
  items: { id: string; content: string; format: string }[];
} {
  return JSON.parse(String(init?.body));
}

beforeEach(() => {
  vi.useFakeTimers();
  setApiInstance(new ApiClient("https://multica.test"));
  setCurrentWorkspace(workspaceSlug, workspaceId);
  useTranslationStore.getState().setMode("auto");
  useTranslationStore.getState().setTargetLanguage("en");
  fetchMock.mockReset().mockImplementation(async (_url, init) => Response.json({
    items: requestBody(init).items.map(({ id }, index) => ({
      id, status: "ok", translation: `Translated label ${index + 1}`, sourceLanguage: "zh-Hans", cached: false,
    })),
  }));
  vi.stubGlobal("fetch", fetchMock);
});

afterEach(async () => {
  cleanup();
  await vi.runOnlyPendingTimersAsync();
  setCurrentWorkspace(null, null);
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

describe("TranslatedText", () => {
  it("renders 32 short names from one plain batch, retaining the originals on hover and on mode change", async () => {
    const names = [
      "方案评审",
      "开发中",
      "新项目",
      "研发交付",
      "未命名视图",
      "研发测试 WIP",
      "o2o-menu日志级别调整",
      "BOH 自制品查询列表的 OperateTime 按门店时区展示",
      ...Array.from({ length: 24 }, (_, index) => `待处理需求 ${index + 1}`),
    ];
    const { container } = render(
      <WorkspaceSlugProvider slug={workspaceSlug}>
        {names.map((name) => <div key={name} className="truncate"><TranslatedText text={name} /></div>)}
      </WorkspaceSlugProvider>,
    );
    const rows = [...container.children];
    const expectOriginalText = () => {
      expect(rows.map((row) => row.textContent)).toEqual(names);
      expect(rows.every((row) => row.childElementCount === 0)).toBe(true);
    };

    expectOriginalText();
    await act(() => vi.advanceTimersByTimeAsync(39));
    expect(fetchMock).not.toHaveBeenCalled();
    expectOriginalText();
    await act(() => vi.advanceTimersByTimeAsync(1));

    expect(fetchMock).toHaveBeenCalledTimes(1);
    const [url, init] = fetchMock.mock.calls[0] ?? [];
    expect(url).toBe("https://multica.test/api/atp-translate/v1/translations/batch");
    expect(new Headers(init?.headers).get("X-Workspace-ID")).toBe(workspaceId);
    expect(requestBody(init)).toMatchObject({
      targetLanguage: "en",
      items: names.map((content) => ({ content, format: "plain" })),
    });
    const expectTranslations = () => {
      const spans = [...container.querySelectorAll<HTMLSpanElement>('span[data-translated-text="true"]')];
      expect(spans.map((span) => span.title)).toEqual(names);
      expect(spans.map((span) => span.textContent)).toEqual(names.map((_, index) => `Translated label ${index + 1}`));
    };

    expectTranslations();
    act(() => useTranslationStore.getState().setMode("manual"));
    expectOriginalText();
    await act(async () => useTranslationStore.getState().setMode("auto"));
    expectTranslations();
    act(() => useTranslationStore.getState().setMode("off"));
    expectOriginalText();
    await act(() => vi.advanceTimersByTimeAsync(40));
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });

  it("keeps bare text when disabled, already in the target language, or outside the active workspace", async () => {
    const { container } = render(
      <>
        <TranslatedText text="未绑定工作区" />
        <WorkspaceSlugProvider slug="another-workspace">
          <TranslatedText text="非当前工作区" />
        </WorkspaceSlugProvider>
        <WorkspaceSlugProvider slug={workspaceSlug}>
          <TranslatedText text="停用翻译" enabled={false} />
          <TranslatedText text="code review" />
        </WorkspaceSlugProvider>
      </>,
    );

    await act(() => vi.advanceTimersByTimeAsync(40));
    expect(fetchMock).not.toHaveBeenCalled();
    expect(container.childElementCount).toBe(0);
    expect(container.textContent).toBe("未绑定工作区非当前工作区停用翻译code review");
  });

  it("keeps bare text when the batch fails", async () => {
    fetchMock.mockResolvedValueOnce(new Response(null, { status: 503 }));
    const { container } = render(
      <WorkspaceSlugProvider slug={workspaceSlug}>
        <TranslatedText text="翻译服务暂不可用" />
      </WorkspaceSlugProvider>,
    );

    await act(() => vi.advanceTimersByTimeAsync(40));
    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(container.childElementCount).toBe(0);
    expect(container.textContent).toBe("翻译服务暂不可用");
  });
});
