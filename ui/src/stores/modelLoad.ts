import { writable } from "svelte/store";
import { loadModel, unloadSingleModel } from "./api";
import type { Model } from "../lib/types";

export const pendingLoads = writable<Record<string, boolean>>({});
export const pendingLoadStartedAt = writable<Record<string, number>>({});
export const loadErrors = writable<Record<string, string>>({});
const loadControllers = new Map<string, AbortController>();

export function clearLoadError(id: string): void {
  loadErrors.update((errs) => {
    if (!(id in errs)) return errs;
    const next = { ...errs };
    delete next[id];
    return next;
  });
}

export async function handleLoadModel(id: string): Promise<void> {
  if (isPending(id)) return;

  const controller = new AbortController();
  loadControllers.set(id, controller);
  clearLoadError(id);
  pendingLoads.update((p) => ({ ...p, [id]: true }));
  pendingLoadStartedAt.update((p) => ({ ...p, [id]: Date.now() }));
  try {
    await loadModel(id, controller.signal);
    clearLoadError(id);
  } catch (e) {
    if (!(e instanceof DOMException && e.name === "AbortError")) {
      const msg = e instanceof Error ? e.message : String(e);
      loadErrors.update((errs) => ({ ...errs, [id]: msg || "模型启动失败" }));
    }
  } finally {
    loadControllers.delete(id);
    pendingLoads.update((p) => {
      const next = { ...p };
      delete next[id];
      return next;
    });
    pendingLoadStartedAt.update((p) => {
      const next = { ...p };
      delete next[id];
      return next;
    });
  }
}

export function cancelLoad(id: string): void {
  loadControllers.get(id)?.abort();
}

export function isPending(id: string): boolean {
  let val = false;
  pendingLoads.subscribe((p) => (val = !!p[id]))();
  return val;
}

export function onToggleLoad(m: Model): void {
  if (m.state === "stopped" && isPending(m.id)) {
    cancelLoad(m.id);
  } else if (m.state === "stopped") {
    void handleLoadModel(m.id);
  } else if (m.state === "ready") {
    clearLoadError(m.id);
    void unloadSingleModel(m.id);
  }
}

// loadingPercent is the reported loading progress as a whole percentage, or
// undefined when the model is not starting or its upstream reports none. It
// rounds down so a load that is not finished never shows 100%.
export function loadingPercent(m: Model | undefined): number | undefined {
  if (m?.state !== "starting" || m.loadingProgress === undefined) return undefined;
  return Math.floor(Math.min(Math.max(m.loadingProgress, 0), 1) * 100);
}

// loadingMessage is the upstream's reported loading step while starting.
export function loadingMessage(m: Model | undefined): string {
  return m?.state === "starting" ? (m.loadingMessage ?? "") : "";
}

export function statusDotColor(m: Model | undefined, pending = false): string {
  if (!m) return "bg-muted-foreground/40";
  if (m.state === "ready") return "bg-success";
  if (m.state === "starting" || m.state === "stopping" || (pending && m.state === "stopped")) {
    return "bg-warning animate-pulse";
  }
  return "bg-muted-foreground/40";
}

export function formatElapsedSec(startedAt: number | undefined, nowMs: number): string {
  if (!startedAt) return "";
  const sec = Math.max(0, Math.floor((nowMs - startedAt) / 1000));
  if (sec < 60) return `${sec}s`;
  const min = Math.floor(sec / 60);
  const rem = sec % 60;
  return `${min}m${rem}s`;
}
