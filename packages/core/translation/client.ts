import { api } from "../api";
import { getCurrentWsId } from "../platform/workspace-storage";
import { cacheTranslation, clearTranslationCache, readCachedTranslation, translationCacheKey } from "./store";
import { parseTranslationItems, TRANSLATION_PATH, type BatchRequest, type TranslationLanguage, type TranslationResult } from "./types";

const BATCH_WINDOW_MS = 40;
const MAX_BATCH_SIZE = 50;
const MAX_ITEM_CHARS = 30_000;
const MAX_BATCH_CHARS = 60_000;
const TIMEOUT_MS = 30_000;
const ERROR_RESULT = { status: "error" } as const;

interface TranslationInput {
  wsId: string;
  targetLanguage: TranslationLanguage;
  content: string;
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

async function sendBatch(
  scope: Omit<TranslationInput, "content"> & { token: string | null; signal: AbortSignal },
  jobs: Job[],
) {
  const { wsId, targetLanguage, token, signal } = scope;
  let results: ReturnType<typeof parseTranslationItems> | undefined;
  try {
    if (!signal.aborted && wsId === getCurrentWsId() && token === api.getToken()) {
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
        signal: AbortSignal.any([signal, AbortSignal.timeout(TIMEOUT_MS)]),
      });
      if (response.ok) results = parseTranslationItems(await response.json());
    }
  } catch {
    // The translation service is optional for reading the original Markdown.
  }

  for (const { item, cacheKey, resolve } of jobs) {
    const response = signal.aborted ? undefined : results?.get(item.id);
    let result: TranslationResult = ERROR_RESULT;
    if (response?.status === "ok" && response.translation.trim()) {
      result = {
        status: "ok",
        translation: response.translation,
        sourceLanguage: response.sourceLanguage,
        cached: response.cached,
      };
    } else if (response?.status === "skipped") {
      result = { status: "skipped" };
    }
    if (result.status !== "error") cacheTranslation(cacheKey, item.content, result);
    resolve(result);
  }
}

/** Queue Markdown under the active workspace and share pending requests for identical source. */
export function translateContent({ wsId, targetLanguage, content }: TranslationInput): Promise<TranslationResult> {
  if (!wsId || wsId !== getCurrentWsId()) return Promise.resolve(ERROR_RESULT);
  if (content.length === 0 || content.length > MAX_ITEM_CHARS) return Promise.resolve(ERROR_RESULT);
  const cacheKey = translationCacheKey(wsId, targetLanguage, content);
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
  const existing = requests.get(content);
  if (existing) return existing;

  const request = new Promise<TranslationResult>((resolve) => {
    const item = { id: String(++nextId), content, format: "markdown" } as const;
    if (pending.length === 0) {
      setTimeout(() => {
        const scope = { wsId, targetLanguage, token, signal };
        let jobs: Job[] = [];
        let chars = 0;
        for (const job of pending.splice(0)) {
          const length = job.item.content.length;
          if (jobs.length === MAX_BATCH_SIZE || chars + length > MAX_BATCH_CHARS) {
            void sendBatch(scope, jobs);
            jobs = [];
            chars = 0;
          }
          jobs.push(job);
          chars += length;
        }
        if (jobs.length) void sendBatch(scope, jobs);
      }, BATCH_WINDOW_MS);
    }
    pending.push({ item, cacheKey, resolve });
  }).then((result) => {
    requests.delete(content);
    if (!requests.size && queues.get(key)?.requests === requests) queues.delete(key);
    return result;
  });
  requests.set(content, request);
  return request;
}
