import { api } from "../api";
import { getCurrentWsId } from "../platform/workspace-storage";
import { cacheTranslation, clearTranslationCache, readCachedTranslation, translationCacheKey } from "./store";
import { parseTranslationItems, TRANSLATION_PATH, type BatchRequest, type TranslationFormat, type TranslationLanguage, type TranslationResult } from "./types";

const BATCH_WINDOW_MS = 40;
const MAX_BATCH_SIZE = 50;
const MAX_ITEM_CHARS = 30_000;
const MAX_BATCH_CHARS = 60_000;
const LONG_ITEM_CHARS = 1_000;
const TIMEOUT_MS = 30_000;
const LONG_TIMEOUT_MS = 60_000;
const errorResult = (error: string): TranslationResult => ({ status: "error", error });

interface TranslationInput {
  wsId: string;
  targetLanguage: TranslationLanguage;
  content: string;
  format?: TranslationFormat;
}

interface Job {
  item: BatchRequest["items"][number];
  cacheKey: string;
  resolve: (result: TranslationResult) => void;
}

interface Queue {
  pending: Job[];
  requests: Map<string, Promise<TranslationResult>>;
}

const queues = new Map<string, Queue>();
let session = new AbortController();
let nextId = 0;

export function clearTranslationSession() {
  session.abort();
  session = new AbortController();
  queues.clear();
  clearTranslationCache();
}

async function readHttpError(response: Response): Promise<string> {
  try {
    const body: unknown = await response.json();
    if (body && typeof body === "object" && "error" in body && typeof body.error === "string" && body.error.trim()) {
      return `http_${response.status}:${body.error.trim()}`;
    }
  } catch {
    // Non-JSON proxy or gateway errors still report the HTTP status code.
  }
  return `http_${response.status}`;
}

async function sendBatch(
  scope: Pick<TranslationInput, "wsId" | "targetLanguage"> & { token: string | null; signal: AbortSignal },
  jobs: Job[],
  timeoutMs = TIMEOUT_MS,
) {
  const { wsId, targetLanguage, token, signal } = scope;
  let results: ReturnType<typeof parseTranslationItems> | undefined;
  let batchError: string | undefined;
  try {
    if (signal.aborted) {
      batchError = "aborted";
    } else if (wsId !== getCurrentWsId() || token !== api.getToken()) {
      batchError = "workspace_changed";
    } else {
      const body: BatchRequest = { targetLanguage, mode: "content", items: jobs.map(({ item }) => item) };
      const headers: Record<string, string> = {
        "Content-Type": "application/json",
        "X-Workspace-ID": wsId,
      };
      if (token) headers.Authorization = `Bearer ${token}`;
      const response = await fetch(`${api.getBaseUrl()}${TRANSLATION_PATH}`, {
        method: "POST",
        headers,
        ...(token ? {} : { credentials: "include" }),
        body: JSON.stringify(body),
        signal: AbortSignal.any([signal, AbortSignal.timeout(timeoutMs)]),
      });
      if (response.ok) results = parseTranslationItems(await response.json());
      else batchError = await readHttpError(response);
    }
  } catch (err) {
    if (signal.aborted) batchError = "aborted";
    else if (err instanceof Error && err.name === "TimeoutError") batchError = "client_timeout";
    else batchError = "network_error";
  }

  for (const { item, cacheKey, resolve } of jobs) {
    const response = signal.aborted ? undefined : results?.get(item.id);
    let result: TranslationResult;
    if (signal.aborted) {
      result = errorResult("aborted");
    } else if (response?.status === "ok" && response.translation.trim()) {
      result = {
        status: "ok",
        translation: response.translation,
        sourceLanguage: response.sourceLanguage,
        cached: response.cached,
      };
    } else if (response?.status === "ok") {
      result = errorResult("empty_translation");
    } else if (response?.status === "skipped") {
      result = { status: "skipped" };
    } else if (response?.status === "error") {
      result = errorResult(response.error);
    } else {
      result = errorResult(batchError ?? "missing_item");
    }
    if (result.status !== "error") {
      cacheTranslation(cacheKey, item.content, result);
    } else if (result.error && result.error !== "aborted" && result.error !== "workspace_changed") {
      console.warn("[translation] failed", { error: result.error, format: item.format, chars: item.content.length });
    }
    resolve(result);
  }
}

/** Queue content under the active workspace, sharing requests with the same format and source. */
export function translateContent({ wsId, targetLanguage, content, format = "markdown" }: TranslationInput): Promise<TranslationResult> {
  if (!wsId || wsId !== getCurrentWsId()) return Promise.resolve(errorResult("workspace_changed"));
  if (content.length === 0) return Promise.resolve(errorResult("empty_content"));
  if (content.length > MAX_ITEM_CHARS) return Promise.resolve(errorResult("content_too_long"));
  const cacheKey = translationCacheKey(wsId, targetLanguage, content, format);
  const cached = readCachedTranslation(cacheKey, content);
  if (cached) return Promise.resolve(cached);

  const token = api.getToken?.() ?? null;
  const signal = session.signal;
  const key = JSON.stringify([wsId, targetLanguage, token]);
  let queue = queues.get(key);
  if (!queue) {
    queue = { pending: [], requests: new Map() };
    queues.set(key, queue);
  }
  const { pending, requests } = queue;
  const requestKey = JSON.stringify([format, content]);
  const existing = requests.get(requestKey);
  if (existing) return existing;

  const request = new Promise<TranslationResult>((resolve) => {
    const item = { id: String(++nextId), content, format };
    if (pending.length === 0) {
      setTimeout(() => {
        const scope = { wsId, targetLanguage, token, signal };
        const flushed = pending.splice(0);
        // Isolate long replies from short titles/comments so one slow report cannot delay or abort the whole screen.
        const lanes: Array<{ list: Job[]; timeoutMs: number }> = [
          { list: flushed.filter(({ item }) => item.content.length <= LONG_ITEM_CHARS), timeoutMs: TIMEOUT_MS },
          { list: flushed.filter(({ item }) => item.content.length > LONG_ITEM_CHARS), timeoutMs: LONG_TIMEOUT_MS },
        ];
        for (const { list, timeoutMs } of lanes) {
          let jobs: Job[] = [];
          let chars = 0;
          for (const job of list) {
            const length = job.item.content.length;
            if (jobs.length === MAX_BATCH_SIZE || chars + length > MAX_BATCH_CHARS) {
              void sendBatch(scope, jobs, timeoutMs);
              jobs = [];
              chars = 0;
            }
            jobs.push(job);
            chars += length;
          }
          if (jobs.length) void sendBatch(scope, jobs, timeoutMs);
        }
      }, BATCH_WINDOW_MS);
    }
    pending.push({ item, cacheKey, resolve });
  }).then((result) => {
    requests.delete(requestKey);
    if (!requests.size && queues.get(key)?.requests === requests) queues.delete(key);
    return result;
  });
  requests.set(requestKey, request);
  return request;
}
