import { useEffect, useRef, useState } from "react";
import { call } from "./rpc";
import type { PageCtx } from "./pages";
import type { RemoteStatus } from "./types";

// The desktop emits a selection event after acquiring the writer lock. A
// passive poll must never undo a newer retry or start a network connection.
export function useLibraryConnection({ boot, refresh, toast }: Pick<PageCtx, "boot" | "refresh" | "toast">) {
  const root = boot?.libraryRoot, libraryKey = boot?.libraryKey;
  const [remote, setRemote] = useState<RemoteStatus | null>(null);
  const [retrying, setRetrying] = useState(false);
  const check = useRef<(retry?: boolean) => void>(() => {});

  useEffect(() => {
    setRemote(null);
    setRetrying(false);
    if (!root) return;
    let request: AbortController | undefined;
    let manual = false;
    let offline = false;
    let notified = false;
    const probe = async (retry = false, event = false) => {
      if (manual || (request && !retry && !event)) return;
      request?.abort();
      const controller = new AbortController();
      request = controller;
      if (retry) {
        manual = true;
        setRetrying(true);
      }
      try {
        const next = await call<RemoteStatus>("remoteStatus", retry ? { retry: true, libraryKey } : undefined, controller.signal);
        if (controller.signal.aborted || next.root !== root) return;
        setRemote(next);
        if (next.reachable && (retry || offline)) {
          if (!event && !notified) refresh();
          if (retry) toast("远程档案库已恢复连接", "success");
        }
        offline = next.remote && !next.reachable;
      } catch (err) {
        if (!controller.signal.aborted && retry) {
          setRemote(old => old && { ...old, error: (err as Error).message });
        }
      } finally {
        if (request === controller) {
          request = undefined;
          notified = false;
          if (retry && !controller.signal.aborted) {
            manual = false;
            setRetrying(false);
          }
        }
      }
    };
    check.current = probe;
    const onChange = () => {
      // App already refreshes the chat list for this same event.
      notified = true;
      void probe(false, true);
    };
    window.addEventListener("tak:remote-library-changed", onChange);
    const timer = window.setInterval(() => void probe(), 30_000);
    void probe();
    return () => {
      check.current = () => {};
      request?.abort();
      window.clearInterval(timer);
      window.removeEventListener("tak:remote-library-changed", onChange);
    };
  }, [root, libraryKey, refresh, toast]);

  return {
    remote: remote?.root === root ? remote : null,
    retrying,
    retryConnection: () => check.current(true),
    probeConnection: () => check.current(),
  };
}
