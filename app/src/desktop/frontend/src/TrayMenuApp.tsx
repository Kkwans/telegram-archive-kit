import { useCallback, useEffect, useState } from "react";
import {
  ExternalLink,
  FolderOpen,
  Globe,
  ListTodo,
  LogOut,
  Monitor,
  Network,
  Power,
  RefreshCw,
  Square,
} from "lucide-react";
import { call } from "./rpc";

interface TrayState {
  version: string;
  proxyRunning: boolean;
  proxyNode?: string;
  runningTasks: number;
  pubRunning: boolean;
  hasCurrentChat: boolean;
}

function syncThemeFromStorage() {
  const saved = localStorage.getItem("tak-theme");
  const theme = saved === "dark" || saved === "light"
    ? saved
    : window.matchMedia?.("(prefers-color-scheme: dark)").matches
      ? "dark"
      : "light";
  document.documentElement.dataset.theme = theme;
}

function cleanNodeName(raw?: string): string {
  if (!raw) return "";
  return raw.replace(/[\u{1F1E6}-\u{1F1FF}]{2}\s*/gu, "").trim();
}

export function TrayMenuApp() {
  const [state, setState] = useState<TrayState | null>(null);
  const [busy, setBusy] = useState("");

  const refresh = useCallback(() => {
    syncThemeFromStorage();
    call<TrayState>("trayState").then(setState).catch(() => undefined);
  }, []);

  useEffect(() => {
    document.documentElement.classList.add("tray-menu-doc");
    document.body.classList.add("tray-menu-body");
    refresh();
    const onOpen = () => refresh();
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        void call("trayAction", { action: "hide" });
      }
    };
    const onContext = (e: MouseEvent) => e.preventDefault();
    window.addEventListener("tak:tray-open", onOpen);
    window.addEventListener("focus", onOpen);
    window.addEventListener("keydown", onKey);
    window.addEventListener("contextmenu", onContext);
    return () => {
      window.removeEventListener("tak:tray-open", onOpen);
      window.removeEventListener("focus", onOpen);
      window.removeEventListener("keydown", onKey);
      window.removeEventListener("contextmenu", onContext);
    };
  }, [refresh]);

  const act = async (action: string) => {
    setBusy(action);
    try {
      const res = await call<TrayState | null>("trayAction", { action });
      if (res && typeof res === "object" && "version" in res) {
        setState(res);
      }
    } catch {
      // ignore; main window notice handles errors
    } finally {
      setBusy("");
    }
  };

  const nodeLabel = cleanNodeName(state?.proxyNode);

  return (
    <div className="tray-popup" role="menu" aria-label="Telegram Archive Kit 托盘菜单">
      <div className="tray-popup-head">
        <img className="tray-popup-logo" src="./app-icon.png" alt="" />
        <div className="tray-popup-brand">
          <strong>Telegram Archive Kit</strong>
          <span>
            <i className={`tray-dot ${state?.proxyRunning ? "on" : ""}`} />
            {state?.proxyRunning ? (nodeLabel || "独立代理运行中") : "独立代理未开启"}
          </span>
        </div>
        {state?.version && <small className="tray-popup-ver">v{state.version}</small>}
      </div>

      <div className="tray-popup-group">
        <button type="button" className="tray-item" role="menuitem" onClick={() => void act("showMain")}>
          <span className="tray-item-icon"><Monitor size={14} /></span>
          <span className="tray-item-text">显示主窗口</span>
        </button>
        <button type="button" className="tray-item" role="menuitem" onClick={() => void act("openTasks")}>
          <span className="tray-item-icon"><ListTodo size={14} /></span>
          <span className="tray-item-text">任务中心</span>
          {!!state?.runningTasks && <span className="tray-badge accent">{state.runningTasks}</span>}
        </button>
        <div className="tray-item-split">
          <button type="button" className="tray-item" role="menuitem" onClick={() => void act("openProxy")}>
            <span className="tray-item-icon"><Network size={14} /></span>
            <span className="tray-item-text">网络代理</span>
          </button>
          <button
            type="button"
            className={`tray-pill-toggle ${state?.proxyRunning ? "on" : ""}`}
            disabled={busy === "toggleProxy"}
            onClick={(e) => {
              e.stopPropagation();
              void act("toggleProxy");
            }}
            title={state?.proxyRunning ? "点击关闭独立代理" : "点击开启独立代理"}
          >
            <Power size={11} />
            <span>{state?.proxyRunning ? "已开" : "已关"}</span>
          </button>
        </div>
      </div>

      <div className="tray-divider" role="separator" />

      <div className="tray-popup-group">
        <button
          type="button"
          className="tray-item"
          role="menuitem"
          disabled={state ? !state.hasCurrentChat : false}
          onClick={() => void act("syncCurrent")}
        >
          <span className="tray-item-icon"><RefreshCw size={14} /></span>
          <span className="tray-item-text">同步当前聊天</span>
        </button>
        <button type="button" className="tray-item" role="menuitem" onClick={() => void act("openLibrary")}>
          <span className="tray-item-icon"><ExternalLink size={14} /></span>
          <span className="tray-item-text">打开归档库网页</span>
        </button>
        <div className="tray-item-split">
          <button type="button" className="tray-item" role="menuitem" onClick={() => void act("openPublish")}>
            <span className="tray-item-icon"><Globe size={14} /></span>
            <span className="tray-item-text">网页部署</span>
            {state?.pubRunning && <span className="tray-badge ok">运行中</span>}
          </button>
          {state?.pubRunning && (
            <button
              type="button"
              className="tray-pill-stop"
              disabled={busy === "stopPublish"}
              onClick={(e) => {
                e.stopPropagation();
                void act("stopPublish");
              }}
              title="停止网页部署"
            >
              <Square size={10} />
              <span>停止</span>
            </button>
          )}
        </div>
        <button type="button" className="tray-item" role="menuitem" onClick={() => void act("revealLogs")}>
          <span className="tray-item-icon"><FolderOpen size={14} /></span>
          <span className="tray-item-text">打开日志目录</span>
        </button>
      </div>

      <div className="tray-divider" role="separator" />

      <div className="tray-popup-group">
        <button type="button" className="tray-item danger" role="menuitem" onClick={() => void act("quit")}>
          <span className="tray-item-icon"><LogOut size={14} /></span>
          <span className="tray-item-text">退出应用</span>
        </button>
      </div>
    </div>
  );
}
