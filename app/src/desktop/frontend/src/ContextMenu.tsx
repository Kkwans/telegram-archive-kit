import { useEffect, useLayoutEffect, useRef, useState, type MouseEvent as ReactMouseEvent, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { CheckSquare, Clipboard, Copy, Scissors } from "lucide-react";

export type ContextMenuItem =
  | { type: "divider" }
  | { type: "label"; label: string }
  | {
      type?: "item";
      label: string;
      icon?: ReactNode;
      hint?: string;
      danger?: boolean;
      disabled?: boolean;
      checked?: boolean;
      onSelect: () => void;
    };

type MenuState = {
  x: number;
  y: number;
  items: ContextMenuItem[];
};

type Listener = (state: MenuState | null) => void;

const listeners = new Set<Listener>();

function emit(state: MenuState | null) {
  listeners.forEach((fn) => fn(state));
}

export function closeContextMenu() {
  emit(null);
}

export function openContextMenu(
  event: ReactMouseEvent | MouseEvent,
  items: ContextMenuItem[],
) {
  event.preventDefault();
  event.stopPropagation();
  const cleaned = compactMenuItems(items);
  if (cleaned.length === 0) {
    emit(null);
    return;
  }
  emit({ x: event.clientX, y: event.clientY, items: cleaned });
}

function compactMenuItems(items: ContextMenuItem[]): ContextMenuItem[] {
  const out: ContextMenuItem[] = [];
  for (const item of items) {
    if (item.type === "divider") {
      if (out.length === 0 || out[out.length - 1].type === "divider") continue;
    }
    out.push(item);
  }
  while (out.length > 0 && out[out.length - 1].type === "divider") {
    out.pop();
  }
  return out;
}

function isEditableElement(el: EventTarget | null): el is HTMLInputElement | HTMLTextAreaElement {
  if (!(el instanceof HTMLElement)) return false;
  if (el instanceof HTMLTextAreaElement) return !el.disabled;
  if (el instanceof HTMLInputElement) {
    const t = (el.type || "text").toLowerCase();
    return !el.disabled && !["checkbox", "radio", "range", "button", "submit", "reset", "file", "color"].includes(t);
  }
  return false;
}

async function copyText(text: string) {
  if (!text) return;
  try {
    await navigator.clipboard.writeText(text);
  } catch {
    try {
      document.execCommand("copy");
    } catch {
      // ignore
    }
  }
}

export function ContextMenuHost() {
  const [menu, setMenu] = useState<MenuState | null>(null);
  const [pos, setPos] = useState<{ left: number; top: number }>({ left: 0, top: 0 });
  const menuRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    const listener: Listener = (next) => setMenu(next);
    listeners.add(listener);
    return () => {
      listeners.delete(listener);
    };
  }, []);

  // Global WebView2 default context menu suppression + clean native edit/selection menu.
  useEffect(() => {
    const onGlobalContextMenu = (e: MouseEvent) => {
      if (e.defaultPrevented) return;
      e.preventDefault();

      const target = e.target;
      if (isEditableElement(target)) {
        const start = target.selectionStart ?? 0;
        const end = target.selectionEnd ?? 0;
        const hasSelection = end > start;
        const readOnly = target.readOnly;
        const selected = hasSelection ? target.value.slice(start, end) : "";
        const items: ContextMenuItem[] = [
          {
            label: "剪切",
            icon: <Scissors size={14} />,
            hint: "Ctrl+X",
            disabled: !hasSelection || readOnly,
            onSelect: () => {
              target.focus();
              void copyText(selected);
              if (!readOnly && hasSelection) {
                target.setRangeText("", start, end, "start");
                target.dispatchEvent(new Event("input", { bubbles: true }));
              }
            },
          },
          {
            label: "复制",
            icon: <Copy size={14} />,
            hint: "Ctrl+C",
            disabled: !hasSelection,
            onSelect: () => {
              target.focus();
              void copyText(selected);
            },
          },
          {
            label: "粘贴",
            icon: <Clipboard size={14} />,
            hint: "Ctrl+V",
            disabled: readOnly,
            onSelect: async () => {
              target.focus();
              try {
                const text = await navigator.clipboard.readText();
                if (typeof text === "string") {
                  const s = target.selectionStart ?? target.value.length;
                  const en = target.selectionEnd ?? target.value.length;
                  target.setRangeText(text, s, en, "end");
                  target.dispatchEvent(new Event("input", { bubbles: true }));
                }
              } catch {
                try {
                  document.execCommand("paste");
                } catch {
                  // ignore
                }
              }
            },
          },
          { type: "divider" },
          {
            label: "全选",
            icon: <CheckSquare size={14} />,
            hint: "Ctrl+A",
            disabled: !target.value,
            onSelect: () => {
              target.focus();
              target.select();
            },
          },
        ];
        emit({ x: e.clientX, y: e.clientY, items });
        return;
      }

      const selectionText = window.getSelection?.()?.toString().trim() ?? "";
      if (selectionText) {
        emit({
          x: e.clientX,
          y: e.clientY,
          items: [
            {
              label: "复制选中内容",
              icon: <Copy size={14} />,
              hint: "Ctrl+C",
              onSelect: () => {
                void copyText(selectionText);
              },
            },
          ],
        });
        return;
      }

      emit(null);
    };

    window.addEventListener("contextmenu", onGlobalContextMenu);
    return () => window.removeEventListener("contextmenu", onGlobalContextMenu);
  }, []);

  useLayoutEffect(() => {
    if (!menu) return;
    const el = menuRef.current;
    const vw = window.innerWidth;
    const vh = window.innerHeight;
    const w = el ? el.offsetWidth : 200;
    const h = el ? el.offsetHeight : 180;
    const pad = 8;
    const left = Math.max(pad, Math.min(menu.x, vw - w - pad));
    const top = Math.max(pad, Math.min(menu.y, vh - h - pad));
    setPos({ left, top });
  }, [menu]);

  useEffect(() => {
    if (!menu) return;
    const close = () => setMenu(null);
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") close();
    };
    const onPointerDown = (e: PointerEvent) => {
      if (menuRef.current && e.target instanceof Node && menuRef.current.contains(e.target)) return;
      close();
    };
    window.addEventListener("pointerdown", onPointerDown, true);
    window.addEventListener("keydown", onKey, true);
    window.addEventListener("blur", close);
    window.addEventListener("resize", close);
    window.addEventListener("scroll", close, true);
    return () => {
      window.removeEventListener("pointerdown", onPointerDown, true);
      window.removeEventListener("keydown", onKey, true);
      window.removeEventListener("blur", close);
      window.removeEventListener("resize", close);
      window.removeEventListener("scroll", close, true);
    };
  }, [menu]);

  if (!menu) return null;

  return createPortal(
    <div
      ref={menuRef}
      className="ctx-menu"
      role="menu"
      style={{ left: `${pos.left}px`, top: `${pos.top}px` }}
      onContextMenu={(e) => {
        e.preventDefault();
        e.stopPropagation();
      }}
    >
      {menu.items.map((item, idx) => {
        if (item.type === "divider") {
          return <div key={`d-${idx}`} className="ctx-menu-divider" role="separator" />;
        }
        if (item.type === "label") {
          return (
            <div key={`l-${idx}`} className="ctx-menu-label">
              {item.label}
            </div>
          );
        }
        return (
          <button
            key={`i-${idx}`}
            type="button"
            role="menuitem"
            className={`ctx-menu-item${item.danger ? " danger" : ""}${item.checked ? " checked" : ""}`}
            disabled={item.disabled}
            onClick={() => {
              if (item.disabled) return;
              setMenu(null);
              item.onSelect();
            }}
          >
            <span className="ctx-menu-icon" aria-hidden="true">
              {item.icon}
            </span>
            <span className="ctx-menu-text">{item.label}</span>
            {item.hint && <span className="ctx-menu-hint">{item.hint}</span>}
          </button>
        );
      })}
    </div>,
    document.body,
  );
}
