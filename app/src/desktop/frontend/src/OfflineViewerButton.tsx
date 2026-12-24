import { useCallback, useEffect, useId, useLayoutEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { Aperture, Archive, ArrowUpRight, Check, ChevronDown, GalleryVerticalEnd, Globe } from "lucide-react";
import type { PageCtx } from "./pages";
import { call } from "./rpc";
import "./OfflineViewerButton.css";

export const webThemes = {
  classic: { name: "经典版", file: "index.html", description: "Prism Archive 原版布局" },
  reader: { name: "映序", file: "reader.html", description: "完整时间线、媒体索引与跨聊天收藏" },
  gallery: { name: "拾光", file: "gallery.html", description: "专注照片与视频，按说明搜索、收藏和放映" },
};

const THEME_ICONS = {
  classic: Archive,
  reader: GalleryVerticalEnd,
  gallery: Aperture,
} as const;

export type WebThemeKey = keyof typeof webThemes;
const LOCAL_THEME_KEY = "tak-local-web-theme";

export function readPreferredWebTheme(): WebThemeKey {
  try {
    const raw = localStorage.getItem(LOCAL_THEME_KEY);
    if (raw === "classic" || raw === "reader" || raw === "gallery") return raw;
  } catch {
    // Ignore storage failures.
  }
  return "classic";
}

function savePreferredWebTheme(theme: WebThemeKey) {
  try {
    localStorage.setItem(LOCAL_THEME_KEY, theme);
  } catch {
    // Ignore storage failures.
  }
}

export function openLibraryWeb(slug = "", opts?: { theme?: WebThemeKey; libraryKey?: string }) {
  const theme = opts?.theme ?? readPreferredWebTheme();
  return call("openLibrary", {
    slug: slug || "",
    theme,
    ...(opts?.libraryKey ? { libraryKey: opts.libraryKey } : {}),
  });
}

export function OfflineViewerButton({ ctx, slug = ctx.selected, variant = "ghost" }: {
  ctx: PageCtx; slug?: string; variant?: "ghost" | "primary" | "sm primary";
}) {
  const [open, setOpen] = useState(false);
  const [preferred, setPreferred] = useState<WebThemeKey>(() => readPreferredWebTheme());
  const [pos, setPos] = useState<{ left: number; top: number; upward: boolean } | null>(null);
  const rootRef = useRef<HTMLDivElement>(null);
  const toggleRef = useRef<HTMLButtonElement>(null);
  const menuRef = useRef<HTMLDivElement>(null);
  const menuId = useId();
  const disabled = !ctx.boot?.libraryRoot;
  const expanded = open && !disabled;

  const openTheme = useCallback((theme: WebThemeKey, persist = false) => {
    setOpen(false);
    if (persist) {
      savePreferredWebTheme(theme);
      setPreferred(theme);
    }
    void openLibraryWeb(slug || "", { theme })
      .catch((err: Error) => ctx.toast(err.message, true));
  }, [ctx, slug]);

  useLayoutEffect(() => {
    if (!expanded || !rootRef.current) return;
    const place = () => {
      const rect = rootRef.current?.getBoundingClientRect();
      if (!rect) return;
      const menuWidth = 286;
      const estimatedHeight = 232;
      const gap = 8;
      const margin = 10;
      const left = Math.max(margin, Math.min(window.innerWidth - menuWidth - margin, rect.right - menuWidth));
      const below = window.innerHeight - rect.bottom - gap - margin;
      const above = rect.top - gap - margin;
      const upward = below < estimatedHeight && above > below;
      setPos({
        left,
        top: upward ? rect.top - gap : rect.bottom + gap,
        upward,
      });
    };
    place();
    const onResize = () => place();
    const onScroll = (e: Event) => {
      if (!menuRef.current?.contains(e.target as Node)) setOpen(false);
    };
    window.addEventListener("resize", onResize);
    window.addEventListener("scroll", onScroll, true);
    return () => {
      window.removeEventListener("resize", onResize);
      window.removeEventListener("scroll", onScroll, true);
    };
  }, [expanded]);

  useEffect(() => {
    if (!expanded) return;
    const onPointerDown = (e: MouseEvent) => {
      const target = e.target as Node;
      if (rootRef.current?.contains(target) || menuRef.current?.contains(target)) return;
      setOpen(false);
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.preventDefault();
        e.stopPropagation();
        setOpen(false);
        toggleRef.current?.focus({ preventScroll: true });
      }
    };
    document.addEventListener("mousedown", onPointerDown);
    document.addEventListener("keydown", onKeyDown, true);
    return () => {
      document.removeEventListener("mousedown", onPointerDown);
      document.removeEventListener("keydown", onKeyDown, true);
    };
  }, [expanded]);

  return (
    <div className="offline-viewer" ref={rootRef}>
      <button
        type="button"
        className={"btn offline-viewer-main " + variant}
        disabled={disabled}
        onClick={() => openTheme(preferred)}
        data-tip={`用${webThemes[preferred].name}打开本地档案库网页${slug ? "（定位到当前聊天）" : ""}`}
      >
        <Globe size={14} />打开档案库网页
      </button>
      <button
        ref={toggleRef}
        type="button"
        className={"btn offline-viewer-toggle " + variant + (expanded ? " is-open" : "")}
        disabled={disabled}
        aria-label="选择本地网页样式"
        aria-haspopup="menu"
        aria-expanded={expanded}
        aria-controls={expanded ? menuId : undefined}
        data-tip="切换默认网页版本（经典版 / 映序 / 拾光）"
        onClick={() => setOpen((v) => !v)}
      >
        <ChevronDown size={14} className="offline-viewer-chevron" />
      </button>
      {expanded && pos && createPortal(
        <div
          id={menuId}
          ref={menuRef}
          className={`offline-viewer-menu${pos.upward ? " is-upward" : ""}`}
          role="menu"
          aria-label="选择本地网页版本"
          style={{ left: pos.left, top: pos.top }}
        >
          <div className="offline-viewer-menu-head">
            <strong>选择本地网页版本</strong>
            <span>记住为默认</span>
          </div>
          {(Object.entries(webThemes) as Array<[WebThemeKey, typeof webThemes[WebThemeKey]]>).map(([key, entry]) => {
            const Icon = THEME_ICONS[key];
            const isPreferred = key === preferred;
            return (
              <button
                key={key}
                type="button"
                role="menuitemradio"
                aria-checked={isPreferred}
                data-theme-key={key}
                className={`offline-viewer-option${isPreferred ? " is-preferred" : ""}`}
                onClick={() => openTheme(key, true)}
              >
                <span className={`offline-viewer-icon is-${key}`}><Icon size={15} /></span>
                <span className="offline-viewer-copy">
                  <b>{entry.name}</b>
                  <small>{entry.description}</small>
                </span>
                {isPreferred
                  ? <Check size={14} className="offline-viewer-check" />
                  : <ArrowUpRight size={14} className="offline-viewer-arrow" />}
              </button>
            );
          })}
        </div>,
        document.body
      )}
    </div>
  );
}
