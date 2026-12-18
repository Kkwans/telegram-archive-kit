import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { openContextMenu } from "./ContextMenu";
import {
  Activity,
  AlertTriangle,
  ArrowDown,
  ArrowUp,
  ArrowUpToLine,
  BarChart3,
  Check,
  ChevronLeft,
  ChevronRight,
  Copy,
  Download,
  Edit3,
  FileUp,
  FolderOpen,
  Gauge,
  Globe,
  GripVertical,
  Layers,
  Loader2,
  MoreVertical,
  Network,
  Plus,
  Radio,
  RefreshCw,
  Search,
  Settings2,
  ShieldCheck,
  Shuffle,
  SlidersHorizontal,
  SmilePlus,
  Sparkles,
  Trash2,
  Wifi,
  X,
  Zap,
} from "lucide-react";
import { call } from "./rpc";
import { bytes } from "./format";
import { ConfirmDialog } from "./ConfirmDialog";
import { Select } from "./Select";
import { ProxySpeedtestTab } from "./ProxySpeedtestTab";
import { ProxyMonitorTab } from "./ProxyMonitorTab";
import {
  CountryFlag,
  extractCountryCode,
  extractMultiplier,
  regionDisplayName,
  shortenCoreVersion,
  stripFlagEmoji,
} from "./proxyMeta";
import type {
  ProxyEgress,
  ProxyGroup,
  ProxyNode,
  ProxyProfile,
  ProxyStatus,
  ProxyStrategyMode,
  ToastKind,
} from "./types";
import type { ProxySidebarTab } from "./ProxySidebarStatus";

type ProxyTab = "nodes" | "profiles" | "speedtest" | "monitor";
type NodeSortMode = "default" | "delay-asc" | "delay-desc" | "name-asc" | "name-desc";

// Module-level snapshot so returning to the Proxy page renders immediately
// without flashing a loading indicator while refreshing in the background.
let cachedProxyStatus: ProxyStatus | null = null;
let cachedProxyTab: ProxyTab | null = null;

const NODE_SORT_OPTIONS: Array<{ value: NodeSortMode; label: string }> = [
  { value: "default", label: "订阅原序" },
  { value: "delay-asc", label: "延迟从低到高" },
  { value: "delay-desc", label: "延迟从高到低" },
  { value: "name-asc", label: "名称 A → Z" },
  { value: "name-desc", label: "名称 Z → A" },
];

const STRATEGY_OPTIONS: Array<{
  value: ProxyStrategyMode;
  label: string;
  desc: string;
}> = [
  { value: "select", label: "指定节点", desc: "固定使用你手动点击选中的节点" },
  { value: "fallback", label: "故障转移", desc: "按分组顺序优先使用主节点，节点超时或无响应自动切换至下一个可用节点" },
  { value: "url-test", label: "自动最优", desc: "自动探测并切换到当前分组延迟最低的可用节点" },
  { value: "load-balance", label: "负载均衡", desc: "按目标主机一致性哈希将连接分散到分组内的可用节点" },
];

const FAILOVER_INTERVAL_OPTIONS = [
  { value: "30", label: "30 秒" },
  { value: "60", label: "60 秒" },
  { value: "120", label: "120 秒" },
];

const DELAY_TEST_URL_PRESETS: Array<{ value: string; label: string; desc: string }> = [
  {
    value: "https://www.gstatic.com/generate_204",
    label: "Google 204（推荐 · Clash / Mihomo 默认）",
    desc: "全球 Anycast 节点覆盖广，零字节 204 响应，行业通用最稳定",
  },
  {
    value: "https://cp.cloudflare.com/generate_204",
    label: "Cloudflare 204",
    desc: "Cloudflare 边缘节点 204 检测，适合测亚太/欧美低延迟线路",
  },
  {
    value: "https://connectivitycheck.gstatic.com/generate_204",
    label: "Android 连通性 204",
    desc: "Google 专门用于系统连通性探测的 204 端点",
  },
  {
    value: "https://captive.apple.com/hotspot-detect.html",
    label: "Apple 连通性检测",
    desc: "苹果官方极轻量检测页，适合非 Google 路由参考",
  },
  {
    value: "https://api.telegram.org",
    label: "Telegram API 直达测速",
    desc: "直测 Telegram 服务器往返延迟，最贴近 TAK 归档下载实际体验",
  },
  {
    value: "__custom__",
    label: "自定义测试地址…",
    desc: "手动填写任意 http:// 或 https:// 测速 URL",
  },
];

const DELAY_AUTO_INTERVAL_OPTIONS = [
  { value: "0", label: "关闭（仅手动测延迟）" },
  { value: "15", label: "每 15 秒" },
  { value: "30", label: "每 30 秒（推荐）" },
  { value: "60", label: "每 60 秒" },
  { value: "120", label: "每 120 秒" },
];

function strategyLabel(mode?: string): string {
  switch (mode) {
    case "fallback":
      return "故障转移";
    case "url-test":
      return "自动最优";
    case "load-balance":
      return "负载均衡";
    default:
      return "指定节点";
  }
}

function proxyTypeBadge(
  rawType?: string,
  isGroup?: boolean
): { label: string; isGroup: boolean; tone: "urltest" | "fallback" | "lb" | "select" | "node" } {
  const norm = (rawType || "").trim().toLowerCase().replace(/[^a-z]/g, "");
  switch (norm) {
    case "urltest":
      return { label: "自动最优", isGroup: true, tone: "urltest" };
    case "fallback":
      return { label: "故障转移", isGroup: true, tone: "fallback" };
    case "loadbalance":
      return { label: "负载均衡", isGroup: true, tone: "lb" };
    case "selector":
    case "select":
      return { label: "指定节点", isGroup: true, tone: "select" };
    case "relay":
      return { label: "链式代理", isGroup: true, tone: "select" };
    default:
      if (isGroup) {
        return { label: "代理分组", isGroup: true, tone: "select" };
      }
      return { label: rawType || "Proxy", isGroup: false, tone: "node" };
  }
}

function formatRelativeTime(ms: number): string {
  if (!ms) return "从未更新";
  const diff = Math.max(0, Date.now() - ms);
  const min = Math.floor(diff / 60000);
  if (min < 1) return "刚刚";
  if (min < 60) return `${min} 分钟前`;
  const hr = Math.floor(min / 60);
  if (hr < 24) return `${hr} 小时前`;
  const day = Math.floor(hr / 24);
  if (day < 30) return `${day} 天前`;
  const mon = Math.floor(day / 30);
  if (mon < 12) return `${mon} 个月前`;
  return `${Math.floor(mon / 12)} 年前`;
}

function formatExpire(unixSec: number): string {
  if (!unixSec || unixSec <= 0) return "长期有效";
  const d = new Date(unixSec * 1000);
  if (Number.isNaN(d.getTime())) return "长期有效";
  const y = d.getFullYear();
  const m = String(d.getMonth() + 1).padStart(2, "0");
  const day = String(d.getDate()).padStart(2, "0");
  return `${y}-${m}-${day}`;
}

function delayTone(ms: number): "ok" | "warn" | "bad" | "idle" {
  if (ms < 0) return "bad";
  if (ms === 0) return "idle";
  if (ms < 220) return "ok";
  if (ms < 520) return "warn";
  return "bad";
}

function NodeLabel({ name, flagSize = "sm" }: { name: string; flagSize?: "xs" | "sm" | "md" }) {
  const code = extractCountryCode(name);
  const clean = stripFlagEmoji(name) || name;
  return (
    <span className="proxy-name-inline">
      {code && <CountryFlag code={code} size={flagSize} />}
      <span className="proxy-name-text">{clean}</span>
    </span>
  );
}

const GROUP_ICON_TABS: Array<{
  id: "common" | "flags" | "network" | "scene";
  label: string;
  items: Array<{ value: string; label: string }>;
}> = [
  {
    id: "common",
    label: "常用",
    items: [
      { value: "⚡", label: "高速" },
      { value: "🚀", label: "加速" },
      { value: "🌐", label: "全球" },
      { value: "🛡️", label: "稳定" },
      { value: "⭐", label: "精选" },
      { value: "🔥", label: "热门" },
      { value: "💎", label: "专线" },
      { value: "🎯", label: "直达" },
      { value: "🧭", label: "路由" },
      { value: "📡", label: "信号" },
      { value: "🔮", label: "智能" },
      { value: "🏆", label: "优选" },
      { value: "⚙️", label: "自定义" },
      { value: "🔒", label: "加密" },
      { value: "✨", label: "低倍率" },
      { value: "📌", label: "固定" },
    ],
  },
  {
    id: "flags",
    label: "国旗",
    items: [
      { value: "flag:HK", label: "香港" },
      { value: "flag:TW", label: "台湾" },
      { value: "flag:JP", label: "日本" },
      { value: "flag:SG", label: "新加坡" },
      { value: "flag:US", label: "美国" },
      { value: "flag:KR", label: "韩国" },
      { value: "flag:GB", label: "英国" },
      { value: "flag:DE", label: "德国" },
      { value: "flag:FR", label: "法国" },
      { value: "flag:NL", label: "荷兰" },
      { value: "flag:CA", label: "加拿大" },
      { value: "flag:AU", label: "澳大利亚" },
      { value: "flag:TR", label: "土耳其" },
      { value: "flag:IN", label: "印度" },
      { value: "flag:CH", label: "瑞士" },
      { value: "flag:SE", label: "瑞典" },
      { value: "flag:RU", label: "俄罗斯" },
      { value: "flag:CN", label: "中国" },
    ],
  },
  {
    id: "network",
    label: "网络",
    items: [
      { value: "📶", label: "网络" },
      { value: "🛰️", label: "卫星" },
      { value: "🔗", label: "链路" },
      { value: "🔀", label: "分流" },
      { value: "⚖️", label: "均衡" },
      { value: "♻️", label: "故障转移" },
      { value: "☁️", label: "云端" },
      { value: "🖥️", label: "服务器" },
      { value: "🌍", label: "欧非" },
      { value: "🌎", label: "美洲" },
      { value: "🌏", label: "亚太" },
      { value: "🗼", label: "节点" },
      { value: "🚦", label: "策略" },
      { value: "🔋", label: "省流" },
      { value: "💨", label: "极速" },
      { value: "🌊", label: "流量" },
    ],
  },
  {
    id: "scene",
    label: "场景",
    items: [
      { value: "📥", label: "下载" },
      { value: "💬", label: "聊天" },
      { value: "🤖", label: "AI" },
      { value: "🎬", label: "流媒体" },
      { value: "🎮", label: "游戏" },
      { value: "🎵", label: "音乐" },
      { value: "📺", label: "视频" },
      { value: "📦", label: "归档" },
      { value: "💼", label: "办公" },
      { value: "🏠", label: "家用" },
      { value: "🌙", label: "夜间" },
      { value: "☀️", label: "日常" },
      { value: "🎨", label: "设计" },
      { value: "📚", label: "资料" },
      { value: "🛒", label: "购物" },
      { value: "🧪", label: "测试" },
    ],
  },
];

function renderStoredIcon(icon?: string, size: "xs" | "sm" | "md" = "xs") {
  const val = (icon || "").trim();
  if (!val) return null;
  if (val.startsWith("flag:")) {
    const code = val.slice(5).trim().toUpperCase();
    if (code) return <CountryFlag code={code} size={size} />;
    return null;
  }
  return <span className="proxy-group-emoji-icon" aria-hidden="true">{val}</span>;
}

function GroupNameLabel({
  name,
  icon,
  flagSize = "xs",
}: {
  name: string;
  icon?: string;
  flagSize?: "xs" | "sm" | "md";
}) {
  const customIcon = renderStoredIcon(icon, flagSize);
  if (customIcon) {
    const clean = stripFlagEmoji(name) || name;
    return (
      <span className="proxy-name-inline">
        {customIcon}
        <span className="proxy-name-text">{clean}</span>
      </span>
    );
  }
  return <NodeLabel name={name} flagSize={flagSize} />;
}

function GroupIconPicker({
  value,
  onChange,
  disabled,
}: {
  value: string;
  onChange: (next: string) => void;
  disabled?: boolean;
}) {
  const [open, setOpen] = useState(false);
  const [cat, setCat] = useState<"common" | "flags" | "network" | "scene">("common");
  const [pos, setPos] = useState<{ top: number; left: number }>({ top: 0, left: 0 });
  const triggerRef = useRef<HTMLButtonElement | null>(null);
  const popoverRef = useRef<HTMLDivElement | null>(null);

  const updatePos = useCallback(() => {
    const el = triggerRef.current;
    if (!el) return;
    const rect = el.getBoundingClientRect();
    const popW = 296;
    const popH = 248;
    const left = Math.max(12, Math.min(rect.left, window.innerWidth - popW - 12));
    const spaceBelow = window.innerHeight - rect.bottom;
    const top = spaceBelow >= popH + 10 ? rect.bottom + 6 : Math.max(12, rect.top - popH - 6);
    setPos({ top, left });
  }, []);

  useEffect(() => {
    if (!open) return;
    updatePos();
    const onDown = (e: MouseEvent) => {
      const target = e.target as Node;
      if (triggerRef.current?.contains(target) || popoverRef.current?.contains(target)) return;
      setOpen(false);
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.stopPropagation();
        setOpen(false);
      }
    };
    document.addEventListener("mousedown", onDown, true);
    document.addEventListener("keydown", onKey, true);
    window.addEventListener("resize", updatePos);
    return () => {
      document.removeEventListener("mousedown", onDown, true);
      document.removeEventListener("keydown", onKey, true);
      window.removeEventListener("resize", updatePos);
    };
  }, [open, updatePos]);

  const activeCat = GROUP_ICON_TABS.find((t) => t.id === cat) || GROUP_ICON_TABS[0];
  const [hoveredTip, setHoveredTip] = useState<{ label: string; x: number; y: number } | null>(null);

  useEffect(() => {
    if (!open) setHoveredTip(null);
  }, [open, cat]);

  const showCellTip = (label: string, el: HTMLElement) => {
    const rect = el.getBoundingClientRect();
    setHoveredTip({ label, x: rect.left + rect.width / 2, y: rect.top - 8 });
  };

  return (
    <div className="proxy-icon-picker">
      <button
        ref={triggerRef}
        type="button"
        className={`proxy-icon-trigger ${value ? "has-icon" : ""}`}
        disabled={disabled}
        aria-expanded={open}
        aria-label="选择分组图标"
        data-tip={value ? "更换或清除图标" : "设置分组图标"}
        onClick={() => setOpen((v) => !v)}
      >
        {value ? renderStoredIcon(value, "sm") : <SmilePlus size={15} />}
      </button>
      {open &&
        createPortal(
          <div
            ref={popoverRef}
            className="proxy-icon-popover proxy-icon-popover-portal"
            role="dialog"
            aria-label="选择分组图标"
            style={{ top: pos.top, left: pos.left }}
          >
            <div className="proxy-icon-head">
              <div className="proxy-icon-tabs" role="tablist">
                {GROUP_ICON_TABS.map((t) => (
                  <button
                    key={t.id}
                    type="button"
                    role="tab"
                    aria-selected={cat === t.id}
                    className={cat === t.id ? "on" : ""}
                    onClick={() => setCat(t.id)}
                  >
                    {t.label}
                  </button>
                ))}
              </div>
              {value && (
                <button
                  type="button"
                  className="proxy-icon-clear"
                  onClick={() => {
                    onChange("");
                    setOpen(false);
                  }}
                >
                  清除
                </button>
              )}
            </div>
            <div
              className="proxy-icon-grid"
              onMouseLeave={() => setHoveredTip(null)}
              onScroll={() => setHoveredTip(null)}
            >
              {activeCat.items.map((item) => {
                const selected = value === item.value;
                return (
                  <button
                    key={item.value}
                    type="button"
                    className={`proxy-icon-cell ${selected ? "selected" : ""}`}
                    aria-label={item.label}
                    onMouseEnter={(e) => showCellTip(item.label, e.currentTarget)}
                    onFocus={(e) => showCellTip(item.label, e.currentTarget)}
                    onBlur={() => setHoveredTip(null)}
                    onClick={() => {
                      onChange(item.value);
                      setHoveredTip(null);
                      setOpen(false);
                    }}
                  >
                    {renderStoredIcon(item.value, "sm")}
                  </button>
                );
              })}
            </div>
          </div>,
          document.body
        )}
      {open && hoveredTip &&
        createPortal(
          <div
            className="proxy-icon-tooltip"
            role="tooltip"
            style={{ left: hoveredTip.x, top: hoveredTip.y }}
          >
            {hoveredTip.label}
          </div>,
          document.body
        )}
    </div>
  );
}

function resolveGroupStrategy(g?: ProxyGroup | null): ProxyStrategyMode {
  if (!g) return "select";
  if (g.strategyMode === "select" || g.strategyMode === "fallback" || g.strategyMode === "url-test" || g.strategyMode === "load-balance") {
    return g.strategyMode;
  }
  const norm = (g.type || "").trim().toLowerCase().replace(/[^a-z]/g, "");
  if (norm === "fallback") return "fallback";
  if (norm === "urltest") return "url-test";
  if (norm === "loadbalance") return "load-balance";
  return "select";
}

export function ProxyPage({
  toast,
  pickYAML,
  pickExe,
  tabRequest,
  onTabRequestHandled,
}: {
  toast: (text: string, kind?: ToastKind | boolean) => void;
  pickYAML: () => Promise<string>;
  pickExe: () => Promise<string>;
  tabRequest: { tab: ProxySidebarTab } | null;
  onTabRequestHandled: () => void;
}) {
  const [status, setStatus] = useState<ProxyStatus | null>(() => cachedProxyStatus);
  const [loading, setLoading] = useState(() => !cachedProxyStatus);
  const [showSkeleton, setShowSkeleton] = useState(false);
  const [busy, setBusy] = useState("");
  const [tab, setTab] = useState<ProxyTab>(() => tabRequest?.tab || cachedProxyTab || "nodes");
  const [activeGroup, setActiveGroup] = useState(() => {
    if (cachedProxyStatus?.activeGroup) return cachedProxyStatus.activeGroup;
    return cachedProxyStatus?.groups?.[0]?.name || "";
  });

  // Node filtering & sorting
  const [nodeQuery, setNodeQuery] = useState("");
  const [nodeSort, setNodeSort] = useState<NodeSortMode>("default");
  const [onlyAvailable, setOnlyAvailable] = useState(false);
  const [regionFilter, setRegionFilter] = useState<string>("all");
  const [multiplierFilter, setMultiplierFilter] = useState<string>("all");

  // Live streaming latency testing
  const [testingNodes, setTestingNodes] = useState<Set<string>>(new Set());
  const [groupTestProgress, setGroupTestProgress] = useState<{ done: number; total: number } | null>(null);
  const groupTestAbort = useRef<AbortController | null>(null);
  const [delays, setDelays] = useState<Record<string, number>>({});

  // Real egress region state (auto-probed per active node + manual full check banner)
  const [egress, setEgress] = useState<ProxyEgress | null>(null);
  const [egressBannerOpen, setEgressBannerOpen] = useState(false);
  const [checkingEgress, setCheckingEgress] = useState(false);
  const autoProbedKeyRef = useRef("");
  const manualEgress = useRef<AbortController | null>(null);
  const statusRead = useRef<AbortController | null>(null);

  // Add/Edit Profile Modal
  const [modalMode, setModalMode] = useState<"add" | "edit" | null>(null);
  const [editId, setEditId] = useState("");
  const [formName, setFormName] = useState("");
  const [formUrl, setFormUrl] = useState("");
  const [formUseProxy, setFormUseProxy] = useState(false);
  const [menuProfileId, setMenuProfileId] = useState("");
  const menuRef = useRef<HTMLDivElement | null>(null);

  // Custom Group Dual-Pane Builder Modal + Drag-and-drop state
  const [cgModalOpen, setCgModalOpen] = useState(false);
  const [cgEditId, setCgEditId] = useState("");
  const [cgName, setCgName] = useState("");
  const [cgIcon, setCgIcon] = useState("");
  const [cgType, setCgType] = useState<ProxyStrategyMode>("fallback");
  const [cgInterval, setCgInterval] = useState(60);
  const [cgSelectedNodes, setCgSelectedNodes] = useState<string[]>([]);
  const [cgSearch, setCgSearch] = useState("");
  const [cgRegion, setCgRegion] = useState("all");
  const [cgMult, setCgMult] = useState("all");
  const [cgKindFilter, setCgKindFilter] = useState<"all" | "group" | "node">("all");
  const [cgDragIdx, setCgDragIdx] = useState<number | null>(null);
  const [cgDropIdx, setCgDropIdx] = useState<number | null>(null);
  const cgLastClickIdxRef = useRef<number | null>(null);
  const [confirmDeleteGroup, setConfirmDeleteGroup] = useState<{ id: string; name: string } | null>(null);

  // Upstream Group Compact Editor Modal (strategy, interval, optional icon)
  const [upstreamEdit, setUpstreamEdit] = useState<{
    name: string;
    strategyMode: ProxyStrategyMode;
    interval: number;
    icon: string;
  } | null>(null);

  // Proxy Group Tabs horizontal overflow scroll buttons
  const groupTabsRef = useRef<HTMLDivElement | null>(null);
  const [groupTabsScroll, setGroupTabsScroll] = useState({
    overflow: false,
    canLeft: false,
    canRight: false,
  });

  // Delay Test Settings Modal
  const [delayCfgOpen, setDelayCfgOpen] = useState(false);
  const [delayPreset, setDelayPreset] = useState("https://www.gstatic.com/generate_204");
  const [delayCustomUrl, setDelayCustomUrl] = useState("");
  const [delayIntervalDraft, setDelayIntervalDraft] = useState("30");

  // Unified Group Manager Modal (Reorder + Create + Edit all groups)
  const [groupManagerOpen, setGroupManagerOpen] = useState(false);
  const [managerDraft, setManagerDraft] = useState<string[]>([]);
  const [managerDragIdx, setManagerDragIdx] = useState<number | null>(null);
  const [managerDropIdx, setManagerDropIdx] = useState<number | null>(null);

  const applyStatus = useCallback((next: ProxyStatus) => {
    statusRead.current?.abort();
    cachedProxyStatus = next;
    setStatus(next);
    setDelays((prev) => {
      const merged = { ...prev };
      for (const g of next.groups || []) {
        for (const n of g.nodes || []) {
          if (n.delay !== 0 && merged[n.name] === undefined) {
            merged[n.name] = n.delay;
          }
        }
      }
      return merged;
    });
    setActiveGroup((prev) => {
      if (prev && next.groups?.some((g) => g.name === prev)) return prev;
      if (next.activeGroup && next.groups?.some((g) => g.name === next.activeGroup)) return next.activeGroup;
      return next.groups?.[0]?.name || "";
    });
  }, []);

  const refresh = useCallback(async () => {
    statusRead.current?.abort();
    const controller = new AbortController();
    statusRead.current = controller;
    try {
      const next = await call<ProxyStatus>("proxyStatus", undefined, controller.signal);
      if (!controller.signal.aborted) applyStatus(next);
    } catch (e) {
      if (!controller.signal.aborted) toast((e as Error).message, "error");
    } finally {
      if (statusRead.current === controller) {
        statusRead.current = null;
        setLoading(false);
      }
    }
  }, [applyStatus, toast]);

  useEffect(() => {
    if (!tabRequest) return;
    setTab(tabRequest.tab);
    onTabRequestHandled();
  }, [tabRequest, onTabRequestHandled]);

  useEffect(() => {
    cachedProxyTab = tab;
  }, [tab]);

  // Delay cold-start skeleton by 180ms so fast local RPC loads never flash an
  // intermediate loading screen.
  useEffect(() => {
    if (!loading || status) {
      setShowSkeleton(false);
      return;
    }
    const timer = window.setTimeout(() => setShowSkeleton(true), 180);
    return () => window.clearTimeout(timer);
  }, [loading, status]);

  useEffect(() => {
    void refresh();
    return () => {
      statusRead.current?.abort();
      groupTestAbort.current?.abort();
    };
  }, [refresh]);

  useEffect(() => {
    if (!menuProfileId) return;
    const onDown = (e: MouseEvent) => {
      if (menuRef.current && !menuRef.current.contains(e.target as Node)) {
        setMenuProfileId("");
      }
    };
    document.addEventListener("mousedown", onDown);
    return () => document.removeEventListener("mousedown", onDown);
  }, [menuProfileId]);

  // Reset region & multiplier filters when switching group
  useEffect(() => {
    setRegionFilter("all");
    setMultiplierFilter("all");
  }, [activeGroup, status?.activeProfileId]);

  // Automatically probe the REAL egress region whenever the active running node changes
  const displayEffectiveNode = status?.effectiveNode || status?.activeNode || "";
  useEffect(() => {
    setEgress(null);
    setEgressBannerOpen(false);
    setCheckingEgress(false);
    autoProbedKeyRef.current = "";
    return () => manualEgress.current?.abort();
  }, [status?.running, status?.activeProfileId, displayEffectiveNode]);

  useEffect(() => {
    if (!status?.running || !status.activeProfileId || !displayEffectiveNode) {
      autoProbedKeyRef.current = "";
      return;
    }
    const key = `${status.activeProfileId}|${displayEffectiveNode}`;
    if (status.activeEgress?.ok && status.activeEgress.nodeName === displayEffectiveNode) {
      setEgress(status.activeEgress);
      autoProbedKeyRef.current = key;
      return;
    }
    if (autoProbedKeyRef.current === key) return;
    autoProbedKeyRef.current = key;

    const controller = new AbortController();
    setCheckingEgress(true);
    const timer = window.setTimeout(() => {
      call<ProxyEgress>("proxyCheckEgress", undefined, controller.signal)
        .then((res) => {
          if (controller.signal.aborted || (res.nodeName && res.nodeName !== displayEffectiveNode)) return;
          setEgress(res);
        })
        .catch(() => {
          // silent on background auto-probe
        })
        .finally(() => {
          if (!controller.signal.aborted) setCheckingEgress(false);
        });
    }, 280);

    return () => {
      window.clearTimeout(timer);
      controller.abort();
      setCheckingEgress(false);
    };
  }, [status?.running, status?.activeProfileId, displayEffectiveNode, status?.activeEgress]);

  const stopGroupLatencyTest = useCallback(() => {
    if (groupTestAbort.current) {
      groupTestAbort.current.abort();
      groupTestAbort.current = null;
    }
    setGroupTestProgress(null);
    setTestingNodes(new Set());
  }, []);

  const toggleEnabled = async (nextEnabled: boolean) => {
    stopGroupLatencyTest();
    setBusy(nextEnabled ? "正在启动独立代理核心…" : "正在停止独立代理…");
    try {
      const res = await call<ProxyStatus>("proxySetEnabled", { enabled: nextEnabled });
      setEgress(null);
      setEgressBannerOpen(false);
      autoProbedKeyRef.current = "";
      applyStatus(res);
      if (nextEnabled) {
        toast(`独立代理已启用（本地端口 ${res.mixedPort}）`, "success");
        if (res.groups?.length) setTab("nodes");
      } else {
        toast("独立代理已关闭，TAK 恢复常规网络设置", "info");
      }
    } catch (e) {
      toast((e as Error).message, "error");
    } finally {
      setBusy("");
    }
  };

  const installCore = async () => {
    setBusy("正在从官方 GitHub 下载 Mihomo 核心并校验 SHA-256…");
    try {
      const res = await call<ProxyStatus>("proxyInstallCore");
      applyStatus(res);
      toast("Mihomo 核心安装成功", "success");
    } catch (e) {
      toast((e as Error).message, "error");
    } finally {
      setBusy("");
    }
  };

  const importLocalCore = async () => {
    try {
      const path = await pickExe();
      if (!path) return;
      setBusy("正在验证并导入本地 Mihomo 核心…");
      const res = await call<ProxyStatus>("proxyImportCore", { path });
      applyStatus(res);
      toast("已导入本地 Mihomo 核心", "success");
    } catch (e) {
      toast((e as Error).message, "error");
    } finally {
      setBusy("");
    }
  };

  const openAddModal = () => {
    setModalMode("add");
    setEditId("");
    setFormName("");
    setFormUrl("");
    setFormUseProxy(Boolean(status?.subscriptionUseProxy));
  };

  const openEditModal = (p: ProxyProfile) => {
    setMenuProfileId("");
    setModalMode("edit");
    setEditId(p.id);
    setFormName(p.name);
    setFormUrl(p.url || "");
    setFormUseProxy(Boolean(status?.subscriptionUseProxy));
  };

  const submitProfileModal = async () => {
    if (modalMode === "add") {
      if (!formUrl.trim()) {
        toast("请输入订阅链接", "warning");
        return;
      }
      setBusy("正在拉取并解析订阅配置…");
      try {
        const res = await call<ProxyStatus>("proxyImportSubscription", {
          name: formName.trim(),
          url: formUrl.trim(),
          useProxy: formUseProxy,
        });
        applyStatus(res);
        setModalMode(null);
        toast("订阅配置导入成功", "success");
      } catch (e) {
        toast((e as Error).message, "error");
      } finally {
        setBusy("");
      }
    } else if (modalMode === "edit") {
      if (!formName.trim()) {
        toast("配置名称不能为空", "warning");
        return;
      }
      setBusy("正在保存配置…");
      try {
        const res = await call<ProxyStatus>("proxyRenameProfile", {
          id: editId,
          name: formName.trim(),
          url: formUrl.trim(),
        });
        applyStatus(res);
        setModalMode(null);
        toast("配置已更新", "success");
      } catch (e) {
        toast((e as Error).message, "error");
      } finally {
        setBusy("");
      }
    }
  };

  const importLocalYaml = async () => {
    try {
      const path = await pickYAML();
      if (!path) return;
      setBusy("正在导入本地 YAML 配置…");
      const res = await call<ProxyStatus>("proxyImportFile", { path, name: formName.trim() });
      applyStatus(res);
      setModalMode(null);
      toast("本地 YAML 配置导入成功", "success");
    } catch (e) {
      toast((e as Error).message, "error");
    } finally {
      setBusy("");
    }
  };

  const selectProfile = async (id: string) => {
    if (status?.activeProfileId === id) return;
    stopGroupLatencyTest();
    setBusy("正在切换代理配置…");
    try {
      const res = await call<ProxyStatus>("proxySelectProfile", { id });
      setDelays({});
      setEgress(null);
      setEgressBannerOpen(false);
      autoProbedKeyRef.current = "";
      applyStatus(res);
      toast(`已切换到配置「${res.activeProfileName}」`, "success");
    } catch (e) {
      toast((e as Error).message, "error");
    } finally {
      setBusy("");
    }
  };

  const updateProfile = async (p: ProxyProfile, e?: React.MouseEvent) => {
    e?.stopPropagation();
    setMenuProfileId("");
    setBusy(`正在更新订阅「${p.name}」…`);
    try {
      const res = await call<ProxyStatus>("proxyUpdateProfile", {
        id: p.id,
        useProxy: status?.subscriptionUseProxy,
      });
      applyStatus(res);
      toast(`订阅「${p.name}」已更新（${res.profiles.find((x) => x.id === p.id)?.nodeCount ?? 0} 个节点）`, "success");
    } catch (err) {
      toast((err as Error).message, "error");
    } finally {
      setBusy("");
    }
  };

  const deleteProfile = async (p: ProxyProfile) => {
    setMenuProfileId("");
    setBusy(`正在删除配置「${p.name}」…`);
    try {
      const res = await call<ProxyStatus>("proxyDeleteProfile", { id: p.id });
      applyStatus(res);
      toast(`已删除配置「${p.name}」`, "info");
    } catch (e) {
      toast((e as Error).message, "error");
    } finally {
      setBusy("");
    }
  };

  const changeInterface = async (value: string) => {
    const mode = value === "__auto__" ? "auto" : value === "__system__" ? "system" : "manual";
    const name = mode === "manual" ? value : "";
    setBusy("正在切换物理出口网卡…");
    try {
      const res = await call<ProxyStatus>("proxySetInterface", {
        interfaceMode: mode,
        interfaceName: name,
      });
      setEgress(null);
      autoProbedKeyRef.current = "";
      applyStatus(res);
      toast(
        mode === "system"
          ? "已设为跟随系统路由"
          : `已绑定物理网卡：${res.resolvedInterface || name || "自动"}（绕过外部 TUN）`,
        "success"
      );
    } catch (e) {
      toast((e as Error).message, "error");
    } finally {
      setBusy("");
    }
  };

  const toggleSubUseProxy = async () => {
    const next = !status?.subscriptionUseProxy;
    try {
      const res = await call<ProxyStatus>("proxySetInterface", {
        interfaceMode: status?.interfaceMode || "auto",
        interfaceName: status?.interfaceName || "",
        subscriptionUseProxy: next,
      });
      applyStatus(res);
    } catch (e) {
      toast((e as Error).message, "error");
    }
  };

  const openDelaySettings = () => {
    const curUrl = status?.delayTestUrl || "https://www.gstatic.com/generate_204";
    const matched = DELAY_TEST_URL_PRESETS.some((p) => p.value === curUrl && p.value !== "__custom__");
    setDelayPreset(matched ? curUrl : "__custom__");
    setDelayCustomUrl(matched ? "" : curUrl);
    const curInt = status?.delayAutoInterval ?? 30;
    setDelayIntervalDraft(String(curInt));
    setDelayCfgOpen(true);
  };

  const saveDelaySettings = async () => {
    const finalUrl = delayPreset === "__custom__" ? delayCustomUrl.trim() : delayPreset;
    if (!finalUrl || (!finalUrl.startsWith("http://") && !finalUrl.startsWith("https://"))) {
      toast("请输入有效的 http:// 或 https:// 测速地址", "warning");
      return;
    }
    const intervalNum = Math.max(0, Math.min(300, Number(delayIntervalDraft) || 0));
    setBusy("正在保存延迟测试配置…");
    try {
      const res = await call<ProxyStatus>("proxySetDelayConfig", {
        delayTestUrl: finalUrl,
        delayAutoInterval: intervalNum,
      });
      applyStatus(res);
      setDelayCfgOpen(false);
      toast("延迟测试配置已保存", "success");
    } catch (e) {
      toast((e as Error).message, "error");
    } finally {
      setBusy("");
    }
  };

  const changeGroupStrategy = async (
    groupName: string,
    mode: ProxyStrategyMode,
    interval?: number,
    icon?: string
  ) => {
    if (!groupName) return;
    const isActive = status?.activeGroup === groupName;
    setBusy(
      isActive
        ? `正在切换「${groupName}」策略为「${strategyLabel(mode)}」…`
        : `正在更新分组「${groupName}」策略为「${strategyLabel(mode)}」…`
    );
    try {
      const res = await call<ProxyStatus>("proxySetGroupStrategy", {
        group: groupName,
        strategyMode: mode,
        failoverInterval: interval ?? (mode === "fallback" ? 60 : 120),
        ...(icon !== undefined ? { icon } : {}),
      });
      if (isActive) {
        setEgress(null);
        autoProbedKeyRef.current = "";
      }
      applyStatus(res);
      toast(`分组「${groupName}」策略已设为「${strategyLabel(mode)}」`, "success");
    } catch (e) {
      toast((e as Error).message, "error");
    } finally {
      setBusy("");
    }
  };

  const useViewedGroup = async (groupName: string) => {
    if (!groupName) return;
    setBusy(`正在切换使用分组「${groupName}」…`);
    try {
      const res = await call<ProxyStatus>("proxyUseGroup", { group: groupName });
      setEgress(null);
      autoProbedKeyRef.current = "";
      applyStatus(res);
      const grp = res.groups?.find((x) => x.name === groupName);
      const modeLabel = strategyLabel(resolveGroupStrategy(grp));
      toast(`已切换使用「${groupName}」（${modeLabel}）`, "success");
    } catch (e) {
      toast((e as Error).message, "error");
    } finally {
      setBusy("");
    }
  };

  const selectNode = async (group: string, node: string) => {
    try {
      const res = await call<ProxyStatus>("proxySelectNode", { group, node });
      setEgress(res.activeEgress?.ok ? res.activeEgress : null);
      autoProbedKeyRef.current = "";
      applyStatus(res);
      const clean = stripFlagEmoji(node) || node;
      const grp = res.groups?.find((x) => x.name === group);
      if (resolveGroupStrategy(grp) === "fallback") {
        toast(`已将「${clean}」设为「${group}」故障转移首选节点`, "success");
      } else {
        toast(`已切换节点：${clean}`, "success");
      }
    } catch (e) {
      toast((e as Error).message, "error");
    }
  };

  const testNode = async (node: string, e?: React.MouseEvent) => {
    e?.stopPropagation();
    setDelays((prev) => {
      const next = { ...prev };
      delete next[node];
      return next;
    });
    setTestingNodes((prev) => new Set(prev).add(node));
    try {
      const res = await call<{ node: string; delay: number }>("proxyTestDelay", { node });
      setDelays((prev) => ({ ...prev, [res.node]: res.delay }));
    } catch (err) {
      setDelays((prev) => ({ ...prev, [node]: -1 }));
      toast((err as Error).message, "error");
    } finally {
      setTestingNodes((prev) => {
        const next = new Set(prev);
        next.delete(node);
        return next;
      });
    }
  };

  const testCurrentGroupLatency = async () => {
    if (groupTestProgress) {
      stopGroupLatencyTest();
      return;
    }
    // Test strictly the currently visible (filtered) nodes in the active group.
    const targets = visibleNodes.map((n) => n.name);
    if (!targets.length) return;

    const controller = new AbortController();
    groupTestAbort.current = controller;

    setDelays((prev) => {
      const next = { ...prev };
      for (const name of targets) delete next[name];
      return next;
    });
    setTestingNodes(new Set(targets));
    setGroupTestProgress({ done: 0, total: targets.length });

    let cursor = 0;
    let finished = 0;
    const concurrency = Math.min(6, targets.length);

    const worker = async () => {
      while (!controller.signal.aborted) {
        const idx = cursor++;
        if (idx >= targets.length) break;
        const name = targets[idx];
        let delayVal = -1;
        try {
          const res = await call<{ node: string; delay: number }>(
            "proxyTestDelay",
            { node: name },
            controller.signal
          );
          delayVal = res.delay;
        } catch {
          if (controller.signal.aborted) return;
          delayVal = -1;
        }
        if (controller.signal.aborted) return;
        finished++;
        setDelays((prev) => ({ ...prev, [name]: delayVal }));
        setTestingNodes((prev) => {
          const next = new Set(prev);
          next.delete(name);
          return next;
        });
        setGroupTestProgress({ done: finished, total: targets.length });
      }
    };

    await Promise.all(Array.from({ length: concurrency }, () => worker()));
    if (groupTestAbort.current === controller) {
      groupTestAbort.current = null;
      setGroupTestProgress(null);
    }
  };

  const checkEgress = async () => {
    const controller = new AbortController();
    manualEgress.current = controller;
    setCheckingEgress(true);
    try {
      const res = await call<ProxyEgress>("proxyCheckEgress", undefined, controller.signal);
      if (controller.signal.aborted || (res.nodeName && res.nodeName !== displayEffectiveNode)) return;
      setEgress(res);
      setEgressBannerOpen(true);
      if (res.ok) {
        toast(`出口验证成功：${res.ip}（${regionDisplayName(res.countryCode || "") || res.country || "未知地区"}）`, "success");
      } else {
        toast(res.error || "出口验证失败", "error");
      }
    } catch (e) {
      if (!controller.signal.aborted) toast((e as Error).message, "error");
    } finally {
      if (!controller.signal.aborted) setCheckingEgress(false);
    }
  };

  // Custom group modal helpers
  const openCreateCustomGroup = () => {
    setCgEditId("");
    setCgName("");
    setCgIcon("");
    setCgType("fallback");
    setCgInterval(60);
    setCgSelectedNodes([]);
    setCgSearch("");
    setCgRegion("all");
    setCgMult("all");
    setCgKindFilter("all");
    cgLastClickIdxRef.current = null;
    setCgModalOpen(true);
  };

  const openEditGroup = (g: ProxyGroup) => {
    if (g.custom) {
      const raw = status?.customGroups?.find((x) => x.id === g.id || x.name === g.name);
      setCgEditId(raw?.id || g.id || "");
      setCgName(raw?.name || g.name);
      setCgIcon(raw?.icon ?? g.icon ?? "");
      setCgType(raw?.type || resolveGroupStrategy(g));
      setCgInterval(raw?.interval || g.interval || 60);
      setCgSelectedNodes(raw?.nodes ? [...raw.nodes] : g.nodes.map((n) => n.name));
      setCgSearch("");
      setCgRegion("all");
      setCgMult("all");
      setCgKindFilter("all");
      cgLastClickIdxRef.current = null;
      setCgModalOpen(true);
    } else {
      const mode = resolveGroupStrategy(g);
      setUpstreamEdit({
        name: g.name,
        strategyMode: mode,
        interval: g.interval || (mode === "fallback" ? 60 : 120),
        icon: g.icon || "",
      });
    }
  };

  const saveUpstreamGroupEdit = async () => {
    if (!upstreamEdit) return;
    setBusy(`正在保存分组「${upstreamEdit.name}」设置…`);
    try {
      const res = await call<ProxyStatus>("proxySetGroupStrategy", {
        group: upstreamEdit.name,
        strategyMode: upstreamEdit.strategyMode,
        failoverInterval: upstreamEdit.interval,
        icon: upstreamEdit.icon,
      });
      applyStatus(res);
      setManagerDraft((res.groups || []).map((x) => x.name));
      setUpstreamEdit(null);
      toast(`分组「${upstreamEdit.name}」设置已保存`, "success");
    } catch (e) {
      toast((e as Error).message, "error");
    } finally {
      setBusy("");
    }
  };

  const saveCustomGroup = async () => {
    if (!cgName.trim()) {
      toast("请输入自建分组名称", "warning");
      return;
    }
    if (cgSelectedNodes.length === 0) {
      toast("请至少选择一个节点添加到分组", "warning");
      return;
    }
    setBusy("正在保存自建分组并重载代理…");
    try {
      const res = await call<ProxyStatus>("proxySaveCustomGroup", {
        id: cgEditId,
        name: cgName.trim(),
        type: cgType,
        interval: cgInterval,
        icon: cgIcon,
        nodes: cgSelectedNodes,
      });
      applyStatus(res);
      setManagerDraft((res.groups || []).map((x) => x.name));
      setActiveGroup(cgName.trim());
      setCgModalOpen(false);
      toast(`自建分组「${cgName.trim()}」已保存`, "success");
    } catch (e) {
      toast((e as Error).message, "error");
    } finally {
      setBusy("");
    }
  };

  const deleteCustomGroupConfirmed = async (target: { id: string; name: string }) => {
    setConfirmDeleteGroup(null);
    setBusy(`正在删除自建分组「${target.name}」…`);
    try {
      const res = await call<ProxyStatus>("proxyDeleteCustomGroup", { id: target.id });
      applyStatus(res);
      setManagerDraft((res.groups || []).map((x) => x.name));
      setCgModalOpen(false);
      toast(`已删除自建分组「${target.name}」`, "info");
    } catch (err) {
      toast((err as Error).message, "error");
    } finally {
      setBusy("");
    }
  };

  // Drag-and-drop reorder helper
  const reorderList = <T,>(arr: T[], from: number, to: number): T[] => {
    if (from === to || from < 0 || to < 0 || from >= arr.length || to >= arr.length) return arr;
    const next = [...arr];
    const [item] = next.splice(from, 1);
    next.splice(to, 0, item);
    return next;
  };

  const openGroupManager = () => {
    setManagerDraft((status?.groups || []).map((g) => g.name));
    setManagerDragIdx(null);
    setManagerDropIdx(null);
    setGroupManagerOpen(true);
  };

  const saveGroupOrder = async (order: string[]) => {
    setBusy("正在保存分组排序…");
    try {
      const res = await call<ProxyStatus>("proxyReorderGroups", { order });
      applyStatus(res);
      setManagerDraft((res.groups || []).map((g) => g.name));
      setGroupManagerOpen(false);
      toast(order.length ? "分组排序已更新" : "已恢复默认分组顺序", "success");
    } catch (e) {
      toast((e as Error).message, "error");
    } finally {
      setBusy("");
    }
  };

  const interfaceValue =
    status?.interfaceMode === "system"
      ? "__system__"
      : status?.interfaceMode === "manual" && status.interfaceName
      ? status.interfaceName
      : "__auto__";

  const interfaceOptions = useMemo(() => {
    const autoLabel =
      status?.resolvedInterface && status.interfaceMode === "auto"
        ? `自动探测物理网卡（推荐 · 当前：${status.resolvedInterface}）`
        : "自动探测物理网卡（推荐 · 绕过外部 TUN）";
    const opts = [{ value: "__auto__", label: autoLabel }];
    for (const nic of status?.interfaces || []) {
      if (!nic.physical) continue;
      opts.push({
        value: nic.name,
        label: `固定绑定 ${nic.name}${nic.ipv4 ? ` (${nic.ipv4})` : ""}${nic.preferred ? " · 默认物理口" : ""}`,
      });
    }
    opts.push({ value: "__system__", label: "跟随 Windows 系统路由（不绕过外部 TUN）" });
    return opts;
  }, [status]);

  const currentGroupObj = useMemo(
    () => status?.groups?.find((g) => g.name === activeGroup) || status?.groups?.[0] || null,
    [status?.groups, activeGroup]
  );

  const groupFacets = useMemo(() => {
    const list = currentGroupObj?.nodes || [];
    const regionMap = new Map<string, number>();
    const multMap = new Map<string, { value: number; label: string; count: number }>();

    for (const n of list) {
      const code = extractCountryCode(n.name) || "OTHER";
      regionMap.set(code, (regionMap.get(code) || 0) + 1);
      const mult = extractMultiplier(n.name);
      const existing = multMap.get(mult.label);
      if (existing) existing.count++;
      else multMap.set(mult.label, { value: mult.value, label: mult.label, count: 1 });
    }

    const regions = [...regionMap.entries()]
      .map(([code, count]) => ({ code, label: code === "OTHER" ? "其他" : regionDisplayName(code), count }))
      .sort((a, b) => (a.code === "OTHER" ? 1 : b.code === "OTHER" ? -1 : b.count - a.count));

    const multipliers = [...multMap.values()].sort((a, b) => a.value - b.value);
    return { regions, multipliers };
  }, [currentGroupObj]);

  const visibleNodes = useMemo(() => {
    const list = currentGroupObj?.nodes || [];
    const q = nodeQuery.trim().toLowerCase();
    const filtered = list.filter((n) => {
      if (q) {
        const typeLabel = proxyTypeBadge(n.type, n.isGroup).label.toLowerCase();
        if (
          !n.name.toLowerCase().includes(q) &&
          !n.type.toLowerCase().includes(q) &&
          !typeLabel.includes(q)
        ) {
          return false;
        }
      }
      if (onlyAvailable) {
        const d = delays[n.name] ?? n.delay;
        if (d <= 0) return false;
      }
      if (regionFilter !== "all") {
        const code = extractCountryCode(n.name) || "OTHER";
        if (code !== regionFilter) return false;
      }
      if (multiplierFilter !== "all") {
        const mult = extractMultiplier(n.name);
        if (mult.label !== multiplierFilter) return false;
      }
      return true;
    });

    if (nodeSort === "default") return filtered;
    const sorted = [...filtered];
    const getDelay = (n: ProxyNode) => delays[n.name] ?? n.delay ?? 0;
    sorted.sort((a, b) => {
      if (nodeSort === "delay-asc" || nodeSort === "delay-desc") {
        const da = getDelay(a);
        const db = getDelay(b);
        const aOk = da > 0;
        const bOk = db > 0;
        if (aOk !== bOk) return aOk ? -1 : 1;
        if (!aOk && !bOk) {
          if (da !== db) return db - da;
          return a.name.localeCompare(b.name, "zh-CN", { numeric: true });
        }
        return nodeSort === "delay-asc" ? da - db : db - da;
      }
      const na = stripFlagEmoji(a.name).toLowerCase();
      const nb = stripFlagEmoji(b.name).toLowerCase();
      return nodeSort === "name-asc"
        ? na.localeCompare(nb, "zh-CN", { numeric: true })
        : nb.localeCompare(na, "zh-CN", { numeric: true });
    });
    return sorted;
  }, [currentGroupObj, nodeQuery, onlyAvailable, regionFilter, multiplierFilter, nodeSort, delays]);

  const allCatalogNodes = useMemo(() => status?.allNodes || [], [status?.allNodes]);

  const cgEditingOrigName = useMemo(() => {
    if (!cgEditId) return "";
    return status?.customGroups?.find((x) => x.id === cgEditId)?.name || "";
  }, [cgEditId, status?.customGroups]);

  // Candidates for Custom Group Builder: other proxy groups (keeping their own strategy) + all leaf nodes.
  const cgCandidateItems = useMemo<ProxyNode[]>(() => {
    const seen = new Set<string>();
    const items: ProxyNode[] = [];
    for (const g of status?.groups || []) {
      if (!g.name) continue;
      if (cgEditId && g.id === cgEditId) continue;
      if (cgEditingOrigName && g.name === cgEditingOrigName) continue;
      if (seen.has(g.name)) continue;
      seen.add(g.name);
      items.push({
        name: g.name,
        type: g.type || "Selector",
        delay: 0,
        isGroup: true,
        resolvedNode: g.now || "",
      });
    }
    for (const n of allCatalogNodes) {
      if (!n.name || seen.has(n.name)) continue;
      seen.add(n.name);
      items.push(n);
    }
    return items;
  }, [status?.groups, allCatalogNodes, cgEditId, cgEditingOrigName]);

  const cgCandidateMap = useMemo(() => {
    const map = new Map<string, ProxyNode>();
    for (const item of cgCandidateItems) map.set(item.name, item);
    return map;
  }, [cgCandidateItems]);

  const cgGroupCount = useMemo(
    () => cgCandidateItems.filter((item) => item.isGroup).length,
    [cgCandidateItems]
  );

  const cgFacets = useMemo(() => {
    const rMap = new Map<string, number>();
    const mMap = new Map<string, { value: number; label: string; count: number }>();
    for (const n of cgCandidateItems) {
      if (n.isGroup) continue;
      const code = extractCountryCode(n.name) || "OTHER";
      rMap.set(code, (rMap.get(code) || 0) + 1);
      const mult = extractMultiplier(n.name);
      const cur = mMap.get(mult.label);
      if (cur) cur.count++;
      else mMap.set(mult.label, { value: mult.value, label: mult.label, count: 1 });
    }
    return {
      regions: [...rMap.entries()]
        .map(([code, count]) => ({ code, label: code === "OTHER" ? "其他" : regionDisplayName(code), count }))
        .sort((a, b) => (a.code === "OTHER" ? 1 : b.code === "OTHER" ? -1 : b.count - a.count)),
      multipliers: [...mMap.values()].sort((a, b) => a.value - b.value),
    };
  }, [cgCandidateItems]);

  const cgFilteredNodes = useMemo(() => {
    const q = cgSearch.trim().toLowerCase();
    return cgCandidateItems.filter((n) => {
      if (cgKindFilter === "group" && !n.isGroup) return false;
      if (cgKindFilter === "node" && n.isGroup) return false;
      if (q) {
        const typeLabel = proxyTypeBadge(n.type, n.isGroup).label.toLowerCase();
        if (
          !n.name.toLowerCase().includes(q) &&
          !n.type.toLowerCase().includes(q) &&
          !typeLabel.includes(q)
        ) {
          return false;
        }
      }
      if (cgRegion !== "all") {
        if (n.isGroup) return false;
        const code = extractCountryCode(n.name) || "OTHER";
        if (code !== cgRegion) return false;
      }
      if (cgMult !== "all") {
        if (n.isGroup) return false;
        if (extractMultiplier(n.name).label !== cgMult) return false;
      }
      return true;
    });
  }, [cgCandidateItems, cgKindFilter, cgSearch, cgRegion, cgMult]);

  useEffect(() => {
    cgLastClickIdxRef.current = null;
  }, [cgKindFilter, cgSearch, cgRegion, cgMult, cgModalOpen]);

  const cgSelectedSet = useMemo(() => new Set(cgSelectedNodes), [cgSelectedNodes]);

  const toggleCgNode = (name: string) => {
    setCgSelectedNodes((prev) =>
      prev.includes(name) ? prev.filter((x) => x !== name) : [...prev, name]
    );
  };

  const handleCgRowClick = (idx: number, name: string, e: React.MouseEvent) => {
    if (
      e.shiftKey &&
      cgLastClickIdxRef.current !== null &&
      cgLastClickIdxRef.current >= 0 &&
      cgLastClickIdxRef.current < cgFilteredNodes.length
    ) {
      const start = Math.min(cgLastClickIdxRef.current, idx);
      const end = Math.max(cgLastClickIdxRef.current, idx);
      const rangeNames = cgFilteredNodes.slice(start, end + 1).map((item) => item.name);
      const shouldSelect = !cgSelectedSet.has(name);
      setCgSelectedNodes((prev) => {
        if (shouldSelect) {
          const set = new Set(prev);
          const next = [...prev];
          for (const itemName of rangeNames) {
            if (!set.has(itemName)) {
              set.add(itemName);
              next.push(itemName);
            }
          }
          return next;
        }
        const removeSet = new Set(rangeNames);
        return prev.filter((x) => !removeSet.has(x));
      });
      cgLastClickIdxRef.current = idx;
      return;
    }
    toggleCgNode(name);
    cgLastClickIdxRef.current = idx;
  };

  const syncGroupTabsScroll = useCallback(() => {
    const el = groupTabsRef.current;
    if (!el) return;
    const overflow = el.scrollWidth > el.clientWidth + 2;
    const canLeft = overflow && el.scrollLeft > 2;
    const canRight = overflow && el.scrollLeft + el.clientWidth < el.scrollWidth - 2;
    setGroupTabsScroll((prev) =>
      prev.overflow === overflow && prev.canLeft === canLeft && prev.canRight === canRight
        ? prev
        : { overflow, canLeft, canRight }
    );
  }, []);

  const scrollGroupTabs = useCallback((dir: -1 | 1) => {
    const el = groupTabsRef.current;
    if (!el) return;
    const delta = Math.max(220, Math.round(el.clientWidth * 0.65)) * dir;
    el.scrollBy({ left: delta, behavior: "smooth" });
  }, []);

  useEffect(() => {
    if (tab !== "nodes" || !status?.running) return;
    const el = groupTabsRef.current;
    if (!el) return;
    const raf = window.requestAnimationFrame(syncGroupTabsScroll);
    const ro = new ResizeObserver(syncGroupTabsScroll);
    ro.observe(el);
    window.addEventListener("resize", syncGroupTabsScroll);
    return () => {
      window.cancelAnimationFrame(raf);
      ro.disconnect();
      window.removeEventListener("resize", syncGroupTabsScroll);
    };
  }, [tab, status?.running, status?.groups, syncGroupTabsScroll]);

  const addFilteredToCg = () => {
    setCgSelectedNodes((prev) => {
      const set = new Set(prev);
      const next = [...prev];
      for (const n of cgFilteredNodes) {
        if (!set.has(n.name)) {
          set.add(n.name);
          next.push(n.name);
        }
      }
      return next;
    });
  };

  const invertFilteredInCg = () => {
    const filteredSet = new Set(cgFilteredNodes.map((n) => n.name));
    setCgSelectedNodes((prev) => {
      const prevSet = new Set(prev);
      const kept = prev.filter((name) => !filteredSet.has(name));
      for (const n of cgFilteredNodes) {
        if (!prevSet.has(n.name)) {
          kept.push(n.name);
        }
      }
      return kept;
    });
  };

  const effectiveDelay = displayEffectiveNode ? delays[displayEffectiveNode] : 0;
  const claimedCode = extractCountryCode(displayEffectiveNode);
  const realEgressCode = egress?.ok ? (egress.countryCode || extractCountryCode(egress.country || "")) : "";
  const egressRegionMismatch = Boolean(claimedCode && realEgressCode && claimedCode !== realEgressCode);

  if (loading && !status) {
    if (!showSkeleton) {
      return <div className="page proxy-page" aria-busy="true" />;
    }
    return (
      <div className="page proxy-page proxy-skeleton-page" aria-busy="true" aria-label="正在读取独立代理状态">
        <div className="page-head">
          <div className="page-head-copy">
            <h1>网络代理</h1>
            <p className="sub">
              TAK 独立内置 Mihomo 代理，绑定物理网卡直出，与外部代理软件 / 系统代理 / TUN 完全隔离，仅接管 TAK 下载与在线请求。
            </p>
          </div>
          <div className="actions">
            <span className="skeleton-pill w-72" />
            <span className="skeleton-pill w-96" />
          </div>
        </div>
        <section className="panel proxy-hero proxy-skeleton-hero">
          <div className="proxy-hero-head">
            <div className="proxy-hero-identity">
              <span className="skeleton-block proxy-sk-orb" />
              <div className="proxy-sk-stack">
                <span className="skeleton-line w-160" />
                <span className="skeleton-line w-220" />
              </div>
            </div>
            <span className="skeleton-pill w-88" />
          </div>
          <div className="proxy-hero-summary-grid">
            {Array.from({ length: 3 }).map((_, i) => (
              <div key={i} className="proxy-hero-metric">
                <span className="skeleton-line w-72" />
                <span className="skeleton-line w-140" />
              </div>
            ))}
          </div>
          <div className="proxy-hero-footer">
            <span className="skeleton-line w-260" />
            <span className="skeleton-line w-120" />
          </div>
        </section>
        <div className="proxy-sk-grid">
          {Array.from({ length: 8 }).map((_, i) => (
            <div key={i} className="panel proxy-sk-card">
              <span className="skeleton-line w-140" />
              <div className="proxy-sk-card-foot">
                <span className="skeleton-line w-56" />
                <span className="skeleton-line w-48" />
              </div>
            </div>
          ))}
        </div>
      </div>
    );
  }

  return (
    <div className="page proxy-page">
      <div className="page-head">
        <div className="page-head-copy">
          <h1>网络代理</h1>
          <p className="sub">
            TAK 独立内置 Mihomo 代理，绑定物理网卡直出，与外部代理软件 / 系统代理 / TUN 完全隔离，仅接管 TAK 下载与在线请求。
          </p>
        </div>
        <div className="actions">
          <button className="btn ghost" onClick={() => void refresh()} disabled={Boolean(busy)}>
            <RefreshCw size={14} /> 刷新
          </button>
          <button
            type="button"
            className="btn ghost"
            disabled={Boolean(busy)}
            onClick={openDelaySettings}
            data-tip="配置延迟测试站点与节点延迟刷新频率"
          >
            <Settings2 size={14} /> 测速设置
          </button>
          {status?.coreInstalled && (
            <button
              className="btn ghost"
              onClick={() => void importLocalCore()}
              disabled={Boolean(busy)}
              data-tip="手动导入本地 mihomo.exe 替换当前内置核心"
            >
              <FileUp size={14} /> 替换核心
            </button>
          )}
          <button className="btn primary" onClick={openAddModal} disabled={Boolean(busy)}>
            <Plus size={14} /> 添加配置
          </button>
        </div>
      </div>

      {/* Hero status & control dashboard */}
      <section className={`panel proxy-hero ${status?.running ? "is-running" : ""}`}>
        <div className="proxy-hero-head">
          <div className="proxy-hero-identity">
            <div className={`proxy-status-orb ${status?.running ? "on" : "off"}`}>
              <ShieldCheck size={20} />
            </div>
            <div className="proxy-hero-title-block">
              <div className="proxy-hero-title">
                <h2>{status?.running ? "独立代理运行中" : "独立代理未开启"}</h2>
                {status?.running && status.mixedPort ? (
                  <>
                    <span
                      className="pill ok"
                      data-tip="TAK 内置独立代理在本机回环地址监听的本地 SOCKS5 端口，仅供 TAK 内部下载与在线请求使用"
                    >
                      本机端口 127.0.0.1:{status.mixedPort}
                    </span>
                    {egress?.ok && egress.ip && (
                      <span
                        className="pill proxy-egress-ip-pill"
                        data-tip={`当前代理节点实际公网出口 IP${egress.org ? ` · ${egress.org}` : ""}`}
                      >
                        出口 IP {egress.ip}
                      </span>
                    )}
                  </>
                ) : (
                  <span className="pill">当前走常规网络 / 手动代理</span>
                )}
              </div>
              {!status?.running && (
                <p className="proxy-hero-idle-note">
                  {status?.coreInstalled
                    ? `已就绪核心：${shortenCoreVersion(status.coreVersion)}（开启后仅接管 TAK，不影响 Windows 系统代理）`
                    : "尚未安装 Mihomo 核心，请一键下载官方核心或导入本地 mihomo.exe"}
                </p>
              )}
            </div>
          </div>

          <div className="proxy-hero-actions">
            {!status?.coreInstalled ? (
              <>
                <button className="btn primary" onClick={() => void installCore()} disabled={Boolean(busy)}>
                  <Download size={14} /> 一键下载核心
                </button>
                <button className="btn ghost" onClick={() => void importLocalCore()} disabled={Boolean(busy)}>
                  <FolderOpen size={14} /> 导入本地核心
                </button>
              </>
            ) : (
              <button
                className={`proxy-switch ${status.enabled ? "on" : ""}`}
                role="switch"
                aria-checked={status.enabled}
                aria-label="开启或关闭内置独立代理"
                disabled={Boolean(busy) || (!status.enabled && (status.profiles?.length || 0) === 0)}
                onClick={() => void toggleEnabled(!status.enabled)}
              >
                <span className="proxy-switch-thumb" />
                <span className="proxy-switch-label">{status.enabled ? "已开启" : "已关闭"}</span>
              </button>
            )}
          </div>
        </div>

        {status?.running && (
          <div className="proxy-hero-summary-grid">
            <div className="proxy-hero-metric">
              <div className="proxy-metric-copy">
                <span className="proxy-metric-label">当前订阅与策略</span>
                <div className="proxy-metric-val">
                  <strong title={status.activeProfileName || ""}>{status.activeProfileName || "—"}</strong>
                </div>
              </div>
              <span className="pill proxy-strategy-pill">{strategyLabel(status.strategyMode)}</span>
            </div>

            <div className="proxy-hero-metric" title={`当前出站节点：${displayEffectiveNode}`}>
              <div className="proxy-metric-copy">
                <span className="proxy-metric-label">当前出站节点</span>
                <div className="proxy-metric-val">
                  <span className="proxy-hero-node-chip">
                    {displayEffectiveNode ? (
                      <NodeLabel name={displayEffectiveNode} flagSize="xs" />
                    ) : (
                      "默认"
                    )}
                  </span>
                </div>
              </div>
              {effectiveDelay > 0 && (
                <em className={`proxy-metric-delay tone-${delayTone(effectiveDelay)}`}>{effectiveDelay} ms</em>
              )}
            </div>

            <div
              className={`proxy-hero-metric ${egressRegionMismatch ? "is-mismatch" : ""}`}
              title={
                egress?.ok
                  ? `真实出口 IP：${egress.ip} · ${[egress.country, egress.region, egress.city].filter(Boolean).join(" / ")}${egress.org ? ` · ${egress.org}` : ""}`
                  : "正在自动探测真实出口地区"
              }
            >
              <div className="proxy-metric-copy">
                <span className="proxy-metric-label">真实出口地区</span>
                <div className="proxy-metric-val">
                  {checkingEgress && !egress?.ok ? (
                    <span className="proxy-metric-muted"><Loader2 size={12} className="spin" /> 探测中…</span>
                  ) : egress?.ok ? (
                    <>
                      {realEgressCode && <CountryFlag code={realEgressCode} size="xs" />}
                      <strong>
                        {regionDisplayName(realEgressCode) || egress.country || "未知"}
                        {egress.city ? ` · ${egress.city}` : ""}
                      </strong>
                      {egressRegionMismatch && (
                        <span className="proxy-mismatch-tag" title="节点标称地区与实际出口 IP 地区不一致">
                          <AlertTriangle size={10} /> 与标称不符
                        </span>
                      )}
                    </>
                  ) : (
                    <span className="proxy-metric-muted">未探测</span>
                  )}
                </div>
              </div>
              <button
                type="button"
                className="btn sm ghost proxy-egress-verify-btn"
                onClick={() => void checkEgress()}
                disabled={!status.running || checkingEgress || Boolean(busy)}
                data-tip="通过 TAK 内置代理探测真实出口 IP、归属地与 Telegram DC 延迟"
              >
                {checkingEgress ? <Loader2 size={13} className="spin" /> : <Globe size={13} />}
                验证出口 IP
              </button>
            </div>
          </div>
        )}

        <div className="proxy-hero-footer">
          <div className="proxy-nic-picker">
            <span
              className="proxy-control-label proxy-hover-hint"
              data-tip="推荐使用「自动探测」：自动识别当前上网的物理网卡（如 WLAN / 以太网）并绕过外部代理 TUN，切换网络后无需重设；「固定绑定」仅在多网卡需锁死某一物理口时使用。"
            >
              <Wifi size={13} /> 独立出站网卡
            </span>
            <div className="proxy-nic-select-wrap">
              <Select
                ariaLabel="选择物理出口网卡"
                value={interfaceValue}
                onChange={(v) => void changeInterface(v)}
                options={interfaceOptions}
              />
            </div>
          </div>

          <div className="proxy-hero-controls-right">
            <label
              className="proxy-inline-switch"
              data-tip="机场订阅域名直连无法访问时开启，通过本地代理拉取与更新订阅"
            >
              <span className="proxy-control-label">通过代理更新订阅</span>
              <span className={`switch ${status?.subscriptionUseProxy ? "on" : ""}`}>
                <input
                  type="checkbox"
                  role="switch"
                  checked={Boolean(status?.subscriptionUseProxy)}
                  onChange={() => void toggleSubUseProxy()}
                  aria-label="通过代理更新订阅"
                />
                <i />
              </span>
            </label>
          </div>
        </div>

        {busy && (
          <div className="proxy-hero-alerts">
            <div className="proxy-inline-status">
              <Loader2 size={14} className="spin" />
              <span>{busy}</span>
            </div>
          </div>
        )}
        {!busy && status?.lastError && (
          <div className="proxy-hero-alerts">
            <div className="proxy-inline-error" role="alert">
              <span>{status.lastError}</span>
            </div>
          </div>
        )}
        {egressBannerOpen && egress && (
          <div className="proxy-hero-alerts">
            <div className={`proxy-egress-banner ${egress.ok ? "ok" : "bad"}`}>
              {egress.ok ? (
                <>
                  <Activity size={15} />
                  <span>
                    <strong>独立代理出口已验证：</strong>
                    <code>{egress.ip}</code> ·{" "}
                    {realEgressCode && <CountryFlag code={realEgressCode} size="xs" />}{" "}
                    {[regionDisplayName(realEgressCode) || egress.country, egress.region, egress.city].filter(Boolean).join(" / ") || "未知地区"}
                    {egress.org ? ` · ${egress.org}` : ""}
                    {egress.telegramMs ? ` · Telegram DC2 ${egress.telegramMs} ms` : ""}
                    {egress.interfaceName ? ` · 经物理网卡 ${egress.interfaceName} 直出` : ""}
                  </span>
                </>
              ) : (
                <span>{egress.error}</span>
              )}
              <button className="icon-btn" aria-label="关闭验证结果" onClick={() => setEgressBannerOpen(false)}>
                <X size={13} />
              </button>
            </div>
          </div>
        )}
      </section>

      {/* Main 4-Tab Bar: 节点选择 | 订阅配置 | 节点测速 | 流量监控 */}
      <div className="proxy-section-bar">
        <div className="tabs" role="tablist" aria-label="代理管理视图">
          <button
            role="tab"
            aria-selected={tab === "nodes"}
            className={tab === "nodes" ? "on" : ""}
            onClick={() => setTab("nodes")}
          >
            <Network size={13} /> 节点选择
            <span className="tab-count">{currentGroupObj?.nodes.length ?? 0}</span>
          </button>
          <button
            role="tab"
            aria-selected={tab === "profiles"}
            className={tab === "profiles" ? "on" : ""}
            onClick={() => setTab("profiles")}
          >
            <Layers size={13} /> 订阅配置
            <span className="tab-count">{status?.profiles?.length ?? 0}</span>
          </button>
          <button
            role="tab"
            aria-selected={tab === "speedtest"}
            className={tab === "speedtest" ? "on" : ""}
            onClick={() => setTab("speedtest")}
          >
            <Gauge size={13} /> 节点测速
          </button>
          <button
            role="tab"
            aria-selected={tab === "monitor"}
            className={tab === "monitor" ? "on" : ""}
            onClick={() => setTab("monitor")}
          >
            <BarChart3 size={13} /> 流量监控
          </button>
        </div>

        {tab === "nodes" && status?.running && (
          <div className="proxy-group-manage-actions">
            <button
              className="btn sm ghost"
              onClick={openGroupManager}
              disabled={Boolean(busy)}
              data-tip="管理代理分组：新建自建分组、编辑分组策略/图标、拖拽排序"
            >
              <SlidersHorizontal size={13} /> 分组管理
            </button>
          </div>
        )}
      </div>

      {/* TAB 2: Profiles Grid */}
      {tab === "profiles" && (
        <section className="proxy-profiles-section">
          {!status?.profiles?.length ? (
            <div className="panel state-box proxy-empty">
              <Layers size={28} />
              <h3>还没有代理配置</h3>
              <p>点击右上角「添加配置」，输入机场 Clash 订阅链接并自定义名称，即可一键导入并切换节点。</p>
              <div className="row-actions">
                <button className="btn primary" onClick={openAddModal}>
                  <Plus size={14} /> 导入订阅链接
                </button>
                <button className="btn ghost" onClick={() => void importLocalYaml()}>
                  <FileUp size={14} /> 导入本地 YAML
                </button>
              </div>
            </div>
          ) : (
            <div className="proxy-profile-grid">
              {status.profiles.map((p) => {
                const isActive = status.activeProfileId === p.id;
                const used = (p.usage?.upload || 0) + (p.usage?.download || 0);
                const total = p.usage?.total || 0;
                const pct = total > 0 ? Math.min(100, Math.round((used * 100) / total)) : 0;
                return (
                  <div
                    key={p.id}
                    className={`proxy-profile-card ${isActive ? "active" : ""}`}
                    role="button"
                    tabIndex={0}
                    onClick={() => void selectProfile(p.id)}
                    onKeyDown={(e) => {
                      if (e.key === "Enter" || e.key === " ") {
                        e.preventDefault();
                        void selectProfile(p.id);
                      }
                    }}
                  >
                    <div className="proxy-profile-head">
                      <div className="proxy-profile-name-wrap">
                        <strong className="proxy-profile-name" title={p.name}>
                          {p.name}
                        </strong>
                        {isActive && (
                          <span className="proxy-active-tag">
                            <Check size={11} /> 当前使用
                          </span>
                        )}
                      </div>
                      <div
                        className="proxy-profile-menu-wrap"
                        ref={menuProfileId === p.id ? menuRef : undefined}
                        onClick={(e) => e.stopPropagation()}
                      >
                        {p.url && (
                          <button
                            className="icon-btn proxy-card-quick-btn"
                            aria-label="更新订阅"
                            data-tip="更新订阅"
                            disabled={Boolean(busy)}
                            onClick={(e) => void updateProfile(p, e)}
                          >
                            <RefreshCw size={13} />
                          </button>
                        )}
                        <button
                          className="icon-btn"
                          aria-label="配置操作"
                          onClick={() => setMenuProfileId((cur) => (cur === p.id ? "" : p.id))}
                        >
                          <MoreVertical size={15} />
                        </button>
                        {menuProfileId === p.id && (
                          <div className="proxy-dropdown" role="menu">
                            {p.url && (
                              <button role="menuitem" onClick={() => void updateProfile(p)}>
                                <RefreshCw size={13} /> 更新订阅
                              </button>
                            )}
                            <button role="menuitem" onClick={() => openEditModal(p)}>
                              <Edit3 size={13} /> 编辑名称/链接
                            </button>
                            <button role="menuitem" className="danger" onClick={() => void deleteProfile(p)}>
                              <Trash2 size={13} /> 删除配置
                            </button>
                          </div>
                        )}
                      </div>
                    </div>

                    {total > 0 ? (
                      <div className="proxy-usage">
                        <div className="proxy-usage-top">
                          <span>
                            {bytes(used)} / {bytes(total)}
                          </span>
                          <span className="proxy-usage-expire">
                            {pct}% · {formatExpire(p.usage.expire)}
                          </span>
                        </div>
                        <div className="proxy-usage-bar">
                          <span style={{ width: `${pct}%` }} />
                        </div>
                      </div>
                    ) : (
                      <div className="proxy-usage-meta muted">
                        <span>{p.nodeCount} 个节点 · {p.source === "file" ? "本地 YAML" : "订阅配置"}</span>
                      </div>
                    )}

                    <div className="proxy-profile-foot">
                      <span className="proxy-profile-time">
                        更新于 {formatRelativeTime(p.updatedAt)}
                      </span>
                      <span className="proxy-profile-count">
                        {p.nodeCount} 个节点 · {p.source === "file" ? "本地配置" : "在线订阅"}
                      </span>
                    </div>
                    {p.lastError && <div className="proxy-card-err">{p.lastError}</div>}
                  </div>
                );
              })}

              <button type="button" className="proxy-profile-add-card" onClick={openAddModal} disabled={Boolean(busy)}>
                <Plus size={18} />
                <span>添加订阅配置</span>
              </button>
            </div>
          )}
        </section>
      )}

      {/* TAB 3: Current Node Speedtest */}
      {tab === "speedtest" && status && (
        <ProxySpeedtestTab status={status} egress={egress} toast={toast} />
      )}

      {/* TAB 4: Traffic Monitor */}
      {tab === "monitor" && status && (
        <ProxyMonitorTab status={status} toast={toast} />
      )}

      {/* TAB 1: Nodes Grid (Unified Compact Command Shell — zero wasted voids!) */}
      {tab === "nodes" && (
        <section className="proxy-nodes-section">
          {!status?.running ? (
            <div className="panel state-box proxy-empty">
              <Network size={28} />
              <h3>独立代理尚未启动</h3>
              <p>
                {status?.profiles?.length
                  ? "点击上方开关启用独立代理后，即可在此按代理组测延迟、切换节点或配置故障转移。"
                  : "请先在「订阅配置」页导入至少一个 Clash 订阅配置，然后开启独立代理。"}
              </p>
              <div className="row-actions">
                {status?.profiles?.length ? (
                  <button
                    className="btn primary"
                    onClick={() => void toggleEnabled(true)}
                    disabled={!status.coreInstalled || Boolean(busy)}
                  >
                    <ShieldCheck size={14} /> 立即启用独立代理
                  </button>
                ) : (
                  <button className="btn primary" onClick={openAddModal}>
                    <Plus size={14} /> 添加订阅配置
                  </button>
                )}
              </div>
            </div>
          ) : (
            <>
              <div className="panel proxy-workspace-shell">
                {/* Row 1: Viewed Group Strategy Control + Use Group Button (left) + Search & Sort (right) */}
                {(() => {
                  const viewedStrategy = resolveGroupStrategy(currentGroupObj);
                  const viewedInterval =
                    currentGroupObj?.interval || (viewedStrategy === "fallback" ? 60 : 120);
                  const isViewingActive = Boolean(
                    currentGroupObj && status.activeGroup && currentGroupObj.name === status.activeGroup
                  );
                  return (
                    <div className="proxy-ws-command-row">
                      <div className="proxy-ws-strategy-group">
                        <div className="proxy-seg" role="radiogroup" aria-label="当前查看分组的出站策略">
                          {STRATEGY_OPTIONS.map((opt) => {
                            const on = viewedStrategy === opt.value;
                            return (
                              <button
                                key={opt.value}
                                type="button"
                                role="radio"
                                aria-checked={on}
                                className={on ? "on" : ""}
                                data-tip={`将「${currentGroupObj?.name || "当前分组"}」策略设为${opt.label}：${opt.desc}`}
                                disabled={Boolean(busy) || !currentGroupObj}
                                onClick={() =>
                                  currentGroupObj &&
                                  void changeGroupStrategy(
                                    currentGroupObj.name,
                                    opt.value,
                                    opt.value === "fallback" ? (viewedInterval || 60) : (viewedInterval || 120)
                                  )
                                }
                              >
                                {opt.value === "fallback" && <RefreshCw size={11} />}
                                {opt.value === "url-test" && <Sparkles size={11} />}
                                {opt.value === "load-balance" && <Shuffle size={11} />}
                                {opt.label}
                              </button>
                            );
                          })}
                        </div>

                        {viewedStrategy !== "select" && currentGroupObj && (
                          <div className="proxy-interval-wrap">
                            <Select
                              ariaLabel="分组健康检测间隔"
                              value={String(viewedInterval)}
                              onChange={(v) =>
                                void changeGroupStrategy(
                                  currentGroupObj.name,
                                  viewedStrategy,
                                  Number(v) || 60
                                )
                              }
                              options={FAILOVER_INTERVAL_OPTIONS}
                            />
                          </div>
                        )}

                        {currentGroupObj &&
                          (isViewingActive ? (
                            <span
                              className="proxy-group-inuse-pill"
                              data-tip={`当前正在使用「${currentGroupObj.name}」的「${strategyLabel(viewedStrategy)}」出站策略`}
                            >
                              <span className="proxy-inuse-dot" aria-hidden="true" />
                              当前使用中
                            </span>
                          ) : (
                            <button
                              type="button"
                              className="btn sm proxy-use-group-btn"
                              disabled={Boolean(busy)}
                              onClick={() => void useViewedGroup(currentGroupObj.name)}
                              data-tip={`切换代理流量到「${currentGroupObj.name}」并应用其「${strategyLabel(viewedStrategy)}」策略`}
                            >
                              <Radio size={12} /> 使用此分组
                            </button>
                          ))}
                      </div>

                      <div className="proxy-ws-filter-pack">
                        <div className="media-search proxy-search-input">
                          <Search size={13} />
                          <input
                            value={nodeQuery}
                            onChange={(e) => setNodeQuery(e.target.value)}
                            placeholder="搜索节点或协议…"
                          />
                          {nodeQuery && (
                            <button className="media-search-clear" aria-label="清除搜索" onClick={() => setNodeQuery("")}>
                              <X size={12} />
                            </button>
                          )}
                        </div>

                        <div className="proxy-sort-select">
                          <Select
                            ariaLabel="节点排序方式"
                            value={nodeSort}
                            onChange={(v) => setNodeSort(v as NodeSortMode)}
                            options={NODE_SORT_OPTIONS}
                          />
                        </div>
                      </div>
                    </div>
                  );
                })()}

                {/* Row 2: Full-width Proxy Groups with dual superposable states (in-use + viewing) */}
                {status.groups && status.groups.length > 0 && (
                  <div className="proxy-ws-groups-row">
                    <div className={`proxy-group-tabs-shell ${groupTabsScroll.overflow ? "has-overflow" : ""}`}>
                      <div
                        ref={groupTabsRef}
                        className="proxy-group-tabs"
                        role="tablist"
                        aria-label="代理组"
                        onScroll={syncGroupTabsScroll}
                        onWheel={(e) => {
                          if (!groupTabsScroll.overflow) return;
                          if (Math.abs(e.deltaY) > Math.abs(e.deltaX)) {
                            e.preventDefault();
                            e.currentTarget.scrollLeft += e.deltaY;
                          }
                        }}
                      >
                        {status.groups.map((g) => {
                          const isViewing = currentGroupObj?.name === g.name;
                          const isInUse = Boolean(status.activeGroup && status.activeGroup === g.name);
                          const gMode = strategyLabel(resolveGroupStrategy(g));
                          return (
                            <div
                              key={g.name}
                              className={`proxy-group-tab-wrap ${isViewing ? "active" : ""} ${isInUse ? "is-in-use" : ""}`}
                            >
                              <button
                                type="button"
                                role="tab"
                                aria-selected={isViewing}
                                className={`proxy-group-tab ${isViewing ? "active" : ""} ${isInUse ? "is-in-use" : ""}`}
                                data-tip={`${g.name} · 策略：${gMode}${isInUse ? " · 当前正在使用" : " · 点击查看分组节点"}`}
                                onClick={() => {
                                  stopGroupLatencyTest();
                                  setActiveGroup(g.name);
                                }}
                              >
                                {isInUse && <span className="proxy-tab-live-dot" aria-label="当前正在使用" />}
                                <GroupNameLabel name={g.name} icon={g.icon} flagSize="xs" />
                                <small>{g.nodes.length}</small>
                              </button>
                            </div>
                          );
                        })}
                      </div>
                      {groupTabsScroll.overflow && (
                        <div className="proxy-group-tabs-nav" aria-label="滚动分组栏">
                          <button
                            type="button"
                            className="proxy-tabs-scroll-btn"
                            aria-label="向左滚动分组"
                            disabled={!groupTabsScroll.canLeft}
                            onClick={() => scrollGroupTabs(-1)}
                          >
                            <ChevronLeft size={14} />
                          </button>
                          <button
                            type="button"
                            className="proxy-tabs-scroll-btn"
                            aria-label="向右滚动分组"
                            disabled={!groupTabsScroll.canRight}
                            onClick={() => scrollGroupTabs(1)}
                          >
                            <ChevronRight size={14} />
                          </button>
                        </div>
                      )}
                    </div>
                  </div>
                )}

                {/* Row 3: Unified Node Filter Strip (Region + Multiplier + Only Available) */}
                <div className="proxy-ws-facets-inline">
                  {groupFacets.regions.length > 1 && (
                    <div className="proxy-chip-group" role="group" aria-label="按地区筛选">
                      <span className="proxy-chip-label">地区</span>
                      <button
                        type="button"
                        className={`proxy-filter-chip ${regionFilter === "all" ? "active" : ""}`}
                        onClick={() => setRegionFilter("all")}
                      >
                        全部
                      </button>
                      {groupFacets.regions.map((r) => (
                        <button
                          key={r.code}
                          type="button"
                          className={`proxy-filter-chip ${regionFilter === r.code ? "active" : ""}`}
                          onClick={() => setRegionFilter((cur) => (cur === r.code ? "all" : r.code))}
                        >
                          {r.code !== "OTHER" && <CountryFlag code={r.code} size="xs" />}
                          <span>{r.label}</span>
                          <small>{r.count}</small>
                        </button>
                      ))}
                    </div>
                  )}

                  {groupFacets.regions.length > 1 && groupFacets.multipliers.length > 1 && (
                    <span className="proxy-toolbar-divider" aria-hidden="true" />
                  )}

                  {groupFacets.multipliers.length > 1 && (
                    <div className="proxy-chip-group" role="group" aria-label="按倍率筛选">
                      <span className="proxy-chip-label">倍率</span>
                      <button
                        type="button"
                        className={`proxy-filter-chip ${multiplierFilter === "all" ? "active" : ""}`}
                        onClick={() => setMultiplierFilter("all")}
                      >
                        全部
                      </button>
                      {groupFacets.multipliers.map((m) => (
                        <button
                          key={m.label}
                          type="button"
                          className={`proxy-filter-chip ${multiplierFilter === m.label ? "active" : ""}`}
                          onClick={() => setMultiplierFilter((cur) => (cur === m.label ? "all" : m.label))}
                        >
                          <span>{m.label}</span>
                          <small>{m.count}</small>
                        </button>
                      ))}
                    </div>
                  )}

                  {(groupFacets.regions.length > 1 || groupFacets.multipliers.length > 1) && (
                    <span className="proxy-toolbar-divider" aria-hidden="true" />
                  )}

                  <button
                    type="button"
                    className={`proxy-filter-chip proxy-avail-chip ${onlyAvailable ? "active" : ""}`}
                    aria-pressed={onlyAvailable}
                    onClick={() => setOnlyAvailable((v) => !v)}
                  >
                    <span className="proxy-chip-dot" />
                    <span>仅看可用</span>
                  </button>

                  {(nodeQuery || onlyAvailable || regionFilter !== "all" || multiplierFilter !== "all") && (
                    <div className="proxy-facets-status">
                      <span className="proxy-ws-count">
                        匹配 <b>{visibleNodes.length}</b> / {currentGroupObj?.nodes.length ?? 0}
                      </span>
                      <button
                        type="button"
                        className="proxy-ws-reset"
                        onClick={() => {
                          setNodeQuery("");
                          setOnlyAvailable(false);
                          setRegionFilter("all");
                          setMultiplierFilter("all");
                        }}
                      >
                        重置
                      </button>
                    </div>
                  )}
                </div>
              </div>

              {/* Nodes Grid */}
              {visibleNodes.length === 0 ? (
                <div className="panel state-box">
                  <p>当前筛选下没有匹配的节点。</p>
                  {(nodeQuery || onlyAvailable || regionFilter !== "all" || multiplierFilter !== "all") && (
                    <button
                      type="button"
                      className="btn sm ghost"
                      onClick={() => {
                        setNodeQuery("");
                        setOnlyAvailable(false);
                        setRegionFilter("all");
                        setMultiplierFilter("all");
                      }}
                    >
                      重置筛选
                    </button>
                  )}
                </div>
              ) : (
                <div className="proxy-node-grid">
                  {visibleNodes.map((n) => {
                    const typeInfo = proxyTypeBadge(n.type, n.isGroup);
                    const isEffective = displayEffectiveNode === n.name;
                    const isPreferred = status.activeNode === n.name;
                    const isSelected =
                      isEffective ||
                      (status.strategyMode === "select" && currentGroupObj?.now === n.name);
                    const testing = testingNodes.has(n.name);
                    const delay = testing ? 0 : (delays[n.name] ?? n.delay ?? 0);
                    const tone = delayTone(delay);
                    const mult = extractMultiplier(n.name);
                    return (
                      <div
                        key={n.name}
                        role="button"
                        tabIndex={0}
                        className={`proxy-node-card ${typeInfo.isGroup ? "is-group-card" : ""} ${isSelected ? "active" : ""}`}
                        onClick={() => void selectNode(currentGroupObj?.name || "", n.name)}
                        onKeyDown={(e) => {
                          if (e.key === "Enter" || e.key === " ") {
                            e.preventDefault();
                            void selectNode(currentGroupObj?.name || "", n.name);
                          }
                        }}
                        onContextMenu={(e) => {
                          openContextMenu(e, [
                            { type: "label", label: stripFlagEmoji(n.name) || n.name },
                            {
                              label: isSelected ? "重新应用此节点" : "切换到此节点",
                              icon: <Check size={14} />,
                              onSelect: () => void selectNode(currentGroupObj?.name || "", n.name),
                            },
                            {
                              label: "测试节点延迟",
                              icon: <Zap size={14} />,
                              disabled: testing,
                              onSelect: () => void testNode(n.name),
                            },
                            { type: "divider" },
                            {
                              label: "复制节点名称",
                              icon: <Copy size={14} />,
                              onSelect: () => {
                                navigator.clipboard?.writeText(n.name).then(() => toast("已复制节点名称")).catch(() => undefined);
                              },
                            },
                          ]);
                        }}
                      >
                        <div className="proxy-node-title" title={n.name}>
                          <div className="proxy-node-head-stack">
                            <NodeLabel name={n.name} flagSize="sm" />
                            {typeInfo.isGroup && n.resolvedNode && (
                              <span className="proxy-group-resolved" title={`当前出站：${n.resolvedNode}`}>
                                当前：{stripFlagEmoji(n.resolvedNode) || n.resolvedNode}
                              </span>
                            )}
                          </div>
                          {isSelected ? (
                            <span className="proxy-node-check-badge" aria-label="当前选中">
                              <Check size={11} strokeWidth={2.6} />
                            </span>
                          ) : isPreferred && status.strategyMode === "fallback" ? (
                            <span className="proxy-primary-tag" title="故障转移首选主节点">主</span>
                          ) : null}
                        </div>
                        <div className="proxy-node-foot">
                          <div className="proxy-node-tags">
                            {typeInfo.isGroup ? (
                              <span className={`proxy-group-strategy-tag tone-${typeInfo.tone}`}>
                                <Layers size={10} />
                                {typeInfo.label}
                              </span>
                            ) : (
                              <span className="proxy-node-type">{typeInfo.label}</span>
                            )}
                            {!typeInfo.isGroup && mult.value !== 1 && (
                              <span className={`proxy-mult-badge ${mult.value < 1 ? "low" : "high"}`}>
                                {mult.label}
                              </span>
                            )}
                          </div>
                          <button
                            type="button"
                            className={`proxy-delay tone-${testing ? "idle" : tone}`}
                            title="点击测试该节点延迟"
                            onClick={(e) => void testNode(n.name, e)}
                          >
                            {testing ? (
                              <Loader2 size={12} className="spin" />
                            ) : delay > 0 ? (
                              `${delay} ms`
                            ) : delay < 0 ? (
                              "超时"
                            ) : (
                              <span className="proxy-delay-idle">
                                <Zap size={10} /> 测延迟
                              </span>
                            )}
                          </button>
                        </div>
                      </div>
                    );
                  })}
                </div>
              )}

              {currentGroupObj && (
                <button
                  type="button"
                  className={`proxy-latency-fab ${groupTestProgress ? "is-testing" : ""}`}
                  disabled={!groupTestProgress && visibleNodes.length === 0}
                  aria-label={
                    groupTestProgress
                      ? `停止测试延迟（已完成 ${groupTestProgress.done}/${groupTestProgress.total}）`
                      : visibleNodes.length !== currentGroupObj.nodes.length
                      ? `测试当前筛选的 ${visibleNodes.length} 个节点延迟`
                      : `测试当前分组 ${visibleNodes.length} 个节点延迟`
                  }
                  data-tip={
                    groupTestProgress
                      ? `正在测试延迟（${groupTestProgress.done}/${groupTestProgress.total}）· 点击停止`
                      : visibleNodes.length !== currentGroupObj.nodes.length
                      ? `测试当前筛选的 ${visibleNodes.length} 个节点延迟`
                      : `测试当前分组 ${visibleNodes.length} 个节点延迟`
                  }
                  onClick={() => void testCurrentGroupLatency()}
                >
                  {groupTestProgress ? <Loader2 size={20} className="spin" /> : <Zap size={19} strokeWidth={2.15} />}
                  {groupTestProgress && (
                    <span className="proxy-fab-badge">
                      {groupTestProgress.done}/{groupTestProgress.total}
                    </span>
                  )}
                </button>
              )}
            </>
          )}
        </section>
      )}

      {/* Add / Edit Subscription Modal */}
      {modalMode && (
        <div
          className="modal-backdrop"
          role="presentation"
          onMouseDown={(e) => {
            if (e.target === e.currentTarget && !busy) setModalMode(null);
          }}
        >
          <div className="modal proxy-modal" role="dialog" aria-modal="true" aria-labelledby="proxy-modal-title">
            <div className="modal-head">
              <div className="modal-head-copy">
                <h2 id="proxy-modal-title">{modalMode === "add" ? "添加代理配置" : "编辑代理配置"}</h2>
                <p className="proxy-modal-sub">支持一键导入 Clash / Mihomo 订阅链接或本地 YAML 配置文件。</p>
              </div>
              <button className="icon-btn" aria-label="关闭" onClick={() => setModalMode(null)} disabled={Boolean(busy)}>
                <X size={15} />
              </button>
            </div>
            <div className="proxy-form">
              <label className="field">
                <span>配置名称（自定义区分，如：赔钱机场-长期）</span>
                <input
                  autoFocus
                  value={formName}
                  onChange={(e) => setFormName(e.target.value)}
                  placeholder="留空则默认使用域名或文件名"
                />
              </label>
              <label className="field">
                <span>Clash / Mihomo 订阅链接</span>
                <input
                  value={formUrl}
                  onChange={(e) => setFormUrl(e.target.value)}
                  placeholder="https://example.com/api/v1/client/subscribe?token=..."
                />
              </label>
              {modalMode === "add" && (
                <button
                  type="button"
                  className={`proxy-toggle-chip ${formUseProxy ? "active" : ""}`}
                  aria-pressed={formUseProxy}
                  onClick={() => setFormUseProxy((v) => !v)}
                >
                  <span className="proxy-chip-dot" />
                  通过代理拉取此订阅（机场域名直连不通时开启）
                </button>
              )}
            </div>
            <div className="modal-actions">
              {modalMode === "add" && (
                <button className="btn ghost" onClick={() => void importLocalYaml()} disabled={Boolean(busy)}>
                  <FileUp size={14} /> 导入本地 YAML
                </button>
              )}
              <span className="spacer" />
              <button className="btn ghost" onClick={() => setModalMode(null)} disabled={Boolean(busy)}>
                取消
              </button>
              <button className="btn primary" onClick={() => void submitProfileModal()} disabled={Boolean(busy)}>
                {busy ? <Loader2 size={14} className="spin" /> : null}
                {modalMode === "add" ? "一键导入" : "保存"}
              </button>
            </div>
          </div>
        </div>
      )}

      {/* Unified Group Manager Modal (Base layer — always below nested create/edit modals) */}
      {groupManagerOpen && (
        <div
          className="modal-backdrop"
          role="presentation"
          onMouseDown={(e) => {
            if (e.target === e.currentTarget && !busy) setGroupManagerOpen(false);
          }}
        >
          <div className="modal proxy-modal proxy-group-manager-modal" role="dialog" aria-modal="true" aria-labelledby="proxy-gm-title">
            <div className="modal-head">
              <div className="modal-head-copy">
                <h2 id="proxy-gm-title">分组管理</h2>
                <p className="proxy-modal-sub">统一管理自建与订阅分组：支持新建分组、编辑策略/图标、拖拽排序。</p>
              </div>
              <div className="proxy-gm-head-actions">
                <button
                  type="button"
                  className="btn sm primary"
                  disabled={Boolean(busy) || cgCandidateItems.length === 0}
                  onClick={openCreateCustomGroup}
                >
                  <Plus size={13} /> 新建分组
                </button>
                <button className="icon-btn" aria-label="关闭" onClick={() => setGroupManagerOpen(false)} disabled={Boolean(busy)}>
                  <X size={15} />
                </button>
              </div>
            </div>
            <div className="proxy-reorder-list">
              {managerDraft.map((name, idx) => {
                const g = status?.groups?.find((x) => x.name === name);
                const gMode = resolveGroupStrategy(g);
                const isInUse = Boolean(status?.activeGroup && status.activeGroup === name);
                const modeTone =
                  gMode === "url-test" ? "urltest" : gMode === "fallback" ? "fallback" : gMode === "load-balance" ? "lb" : "select";
                return (
                  <div
                    key={name}
                    draggable
                    className={`proxy-cg-selected-row proxy-gm-row draggable ${managerDragIdx === idx ? "dragging" : ""} ${managerDropIdx === idx && managerDragIdx !== idx ? "drop-target" : ""}`}
                    onDragStart={(e) => {
                      setManagerDragIdx(idx);
                      e.dataTransfer.effectAllowed = "move";
                      e.dataTransfer.setData("text/plain", String(idx));
                    }}
                    onDragOver={(e) => {
                      e.preventDefault();
                      if (managerDropIdx !== idx) setManagerDropIdx(idx);
                    }}
                    onDrop={(e) => {
                      e.preventDefault();
                      if (managerDragIdx !== null && managerDragIdx !== idx) {
                        setManagerDraft((prev) => reorderList(prev, managerDragIdx, idx));
                      }
                      setManagerDragIdx(null);
                      setManagerDropIdx(null);
                    }}
                    onDragEnd={() => {
                      setManagerDragIdx(null);
                      setManagerDropIdx(null);
                    }}
                  >
                    <span className="proxy-drag-handle" title="拖拽调整顺序">
                      <GripVertical size={13} />
                    </span>
                    <span className="proxy-cg-rank">#{idx + 1}</span>
                    <span className="proxy-cg-row-main">
                      <GroupNameLabel name={name} icon={g?.icon} flagSize="xs" />
                      {g?.custom && <span className="proxy-custom-badge">自建</span>}
                      {isInUse && <span className="proxy-gm-inuse-tag">使用中</span>}
                      <span className={`proxy-group-strategy-tag compact tone-${modeTone}`}>
                        {strategyLabel(gMode)}
                      </span>
                    </span>
                    <span className="proxy-gm-count">{g?.nodes.length ?? 0}</span>
                    <div className="proxy-cg-row-ops">
                      {g && (
                        <button
                          type="button"
                          className="btn sm ghost proxy-gm-edit-btn"
                          disabled={Boolean(busy)}
                          onClick={() => openEditGroup(g)}
                        >
                          <Edit3 size={12} /> 编辑
                        </button>
                      )}
                      <button type="button" className="icon-btn" title="置顶" disabled={idx === 0} onClick={() => setManagerDraft((prev) => reorderList(prev, idx, 0))}>
                        <ArrowUpToLine size={12} />
                      </button>
                      <button type="button" className="icon-btn" title="上移" disabled={idx === 0} onClick={() => setManagerDraft((prev) => reorderList(prev, idx, idx - 1))}>
                        <ArrowUp size={12} />
                      </button>
                      <button type="button" className="icon-btn" title="下移" disabled={idx === managerDraft.length - 1} onClick={() => setManagerDraft((prev) => reorderList(prev, idx, idx + 1))}>
                        <ArrowDown size={12} />
                      </button>
                    </div>
                  </div>
                );
              })}
            </div>
            <div className="modal-actions">
              <button className="btn ghost" onClick={() => void saveGroupOrder([])} disabled={Boolean(busy)}>
                恢复默认顺序
              </button>
              <span className="spacer" />
              <button className="btn ghost" onClick={() => setGroupManagerOpen(false)} disabled={Boolean(busy)}>
                关闭
              </button>
              <button className="btn primary" onClick={() => void saveGroupOrder(managerDraft)} disabled={Boolean(busy)}>
                保存排序
              </button>
            </div>
          </div>
        </div>
      )}

      {/* Dual-Pane Custom Group Builder Modal (Nested above Group Manager!) */}
      {cgModalOpen && (
        <div
          className="modal-backdrop proxy-nested-backdrop"
          role="presentation"
          onMouseDown={(e) => {
            if (e.target === e.currentTarget && !busy) setCgModalOpen(false);
          }}
        >
          <div className="modal proxy-cg-modal" role="dialog" aria-modal="true" aria-labelledby="proxy-cg-title">
            <div className="modal-head">
              <div className="modal-head-copy">
                <h2 id="proxy-cg-title">{cgEditId ? "编辑自建分组" : "新建自建分组"}</h2>
                <p className="proxy-modal-sub">左侧勾选节点或已有分组加入（支持 Shift 范围多选），嵌套分组各自保留独立策略；右侧支持拖拽调整优先级。</p>
              </div>
              <button className="icon-btn" aria-label="关闭" onClick={() => setCgModalOpen(false)} disabled={Boolean(busy)}>
                <X size={15} />
              </button>
            </div>

            <div className="proxy-cg-meta">
              <div className="field proxy-cg-name-field">
                <span>分组名称</span>
                <div className="proxy-cg-name-row">
                  <GroupIconPicker value={cgIcon} onChange={setCgIcon} disabled={Boolean(busy)} />
                  <input
                    autoFocus
                    value={cgName}
                    onChange={(e) => setCgName(e.target.value)}
                    placeholder="例如：日本低倍率故障转移组"
                  />
                </div>
              </div>
              <div className="field proxy-cg-strategy-field">
                <span>分组默认策略</span>
                <div className="proxy-seg">
                  {STRATEGY_OPTIONS.map((opt) => (
                    <button
                      key={opt.value}
                      type="button"
                      className={cgType === opt.value ? "on" : ""}
                      onClick={() => setCgType(opt.value)}
                    >
                      {opt.label}
                    </button>
                  ))}
                </div>
              </div>
              <div className={`field proxy-cg-interval-field ${cgType === "select" ? "is-disabled" : ""}`}>
                <span>检测间隔</span>
                <Select
                  ariaLabel="自建分组健康检测间隔"
                  value={String(cgInterval)}
                  onChange={(v) => setCgInterval(Number(v) || 60)}
                  options={FAILOVER_INTERVAL_OPTIONS}
                  disabled={cgType === "select"}
                />
              </div>
            </div>

            <div className="proxy-cg-panes">
              {/* Left Pane: All Available Nodes & Proxy Groups (Shift range multi-select + Invert) */}
              <div className="proxy-cg-pane">
                <div className="proxy-cg-pane-head">
                  <strong>可选节点与分组（{cgFilteredNodes.length}/{cgCandidateItems.length}）</strong>
                  <div className="proxy-cg-head-actions">
                    <button
                      type="button"
                      className="btn sm ghost"
                      onClick={addFilteredToCg}
                      disabled={cgFilteredNodes.length === 0}
                    >
                      全选当前筛选
                    </button>
                    <button
                      type="button"
                      className="btn sm ghost"
                      onClick={invertFilteredInCg}
                      disabled={cgFilteredNodes.length === 0}
                    >
                      反选
                    </button>
                  </div>
                </div>
                <div className="proxy-cg-filters">
                  <div className="media-search">
                    <Search size={13} />
                    <input
                      value={cgSearch}
                      onChange={(e) => setCgSearch(e.target.value)}
                      placeholder="搜索节点、分组或策略…"
                    />
                    {cgSearch && (
                      <button className="media-search-clear" onClick={() => setCgSearch("")}>
                        <X size={12} />
                      </button>
                    )}
                  </div>
                  <div className="proxy-cg-chip-bar">
                    {cgGroupCount > 0 && (
                      <>
                        <button
                          type="button"
                          className={`proxy-filter-chip ${cgKindFilter === "all" ? "active" : ""}`}
                          onClick={() => setCgKindFilter("all")}
                        >
                          全部
                        </button>
                        <button
                          type="button"
                          className={`proxy-filter-chip ${cgKindFilter === "group" ? "active" : ""}`}
                          onClick={() => {
                            setCgKindFilter((cur) => (cur === "group" ? "all" : "group"));
                            setCgRegion("all");
                            setCgMult("all");
                          }}
                        >
                          <Layers size={10} />
                          <span>代理分组</span>
                          <small>{cgGroupCount}</small>
                        </button>
                        <button
                          type="button"
                          className={`proxy-filter-chip ${cgKindFilter === "node" ? "active" : ""}`}
                          onClick={() => setCgKindFilter((cur) => (cur === "node" ? "all" : "node"))}
                        >
                          <span>普通节点</span>
                          <small>{allCatalogNodes.length}</small>
                        </button>
                      </>
                    )}
                    {cgKindFilter !== "group" && (
                      <>
                        <button
                          type="button"
                          className={`proxy-filter-chip ${cgRegion === "all" ? "active" : ""}`}
                          onClick={() => setCgRegion("all")}
                        >
                          全部地区
                        </button>
                        {cgFacets.regions.slice(0, 8).map((r) => (
                          <button
                            key={r.code}
                            type="button"
                            className={`proxy-filter-chip ${cgRegion === r.code ? "active" : ""}`}
                            onClick={() => setCgRegion((cur) => (cur === r.code ? "all" : r.code))}
                          >
                            {r.code !== "OTHER" && <CountryFlag code={r.code} size="xs" />}
                            <span>{r.label}</span>
                          </button>
                        ))}
                        {cgFacets.multipliers.length > 1 &&
                          cgFacets.multipliers.map((m) => (
                            <button
                              key={m.label}
                              type="button"
                              className={`proxy-filter-chip ${cgMult === m.label ? "active" : ""}`}
                              onClick={() => setCgMult((cur) => (cur === m.label ? "all" : m.label))}
                            >
                              {m.label}
                            </button>
                          ))}
                      </>
                    )}
                  </div>
                </div>
                <div className="proxy-cg-list">
                  {cgFilteredNodes.map((n, idx) => {
                    const checked = cgSelectedSet.has(n.name);
                    const typeInfo = proxyTypeBadge(n.type, n.isGroup);
                    const mult = extractMultiplier(n.name);
                    const d = delays[n.name] ?? n.delay ?? 0;
                    return (
                      <button
                        key={n.name}
                        type="button"
                        className={`proxy-cg-row ${typeInfo.isGroup ? "is-group-row" : ""} ${checked ? "selected" : ""}`}
                        onMouseDown={(e) => {
                          if (e.shiftKey) e.preventDefault();
                        }}
                        onClick={(e) => handleCgRowClick(idx, n.name, e)}
                      >
                        <span className={`proxy-cg-check ${checked ? "on" : ""}`}>
                          {checked && <Check size={11} />}
                        </span>
                        <span className="proxy-cg-row-main" title={n.name}>
                          <NodeLabel name={n.name} flagSize="xs" />
                          {typeInfo.isGroup ? (
                            <span className={`proxy-group-strategy-tag compact tone-${typeInfo.tone}`}>
                              <Layers size={10} />
                              {typeInfo.label}
                            </span>
                          ) : (
                            mult.value !== 1 && (
                              <em className={`proxy-mult-badge ${mult.value < 1 ? "low" : "high"}`}>{mult.label}</em>
                            )
                          )}
                        </span>
                        <span className="proxy-cg-row-delay">
                          {typeInfo.isGroup ? (
                            <span className="tone-idle">分组</span>
                          ) : d > 0 ? (
                            <b className={`tone-${delayTone(d)}`}>{d} ms</b>
                          ) : d < 0 ? (
                            <b className="tone-bad">超时</b>
                          ) : (
                            <span className="tone-idle">—</span>
                          )}
                        </span>
                      </button>
                    );
                  })}
                </div>
              </div>

              {/* Right Pane: Selected Nodes & Nested Groups with Drag-and-Drop Reordering */}
              <div className="proxy-cg-pane">
                <div className="proxy-cg-pane-head">
                  <strong>分组节点（{cgSelectedNodes.length}）· 可拖拽排序</strong>
                  <button
                    type="button"
                    className="btn sm ghost"
                    onClick={() => setCgSelectedNodes([])}
                    disabled={cgSelectedNodes.length === 0}
                  >
                    清空
                  </button>
                </div>
                <div className="proxy-cg-list">
                  {cgSelectedNodes.length === 0 ? (
                    <div className="proxy-cg-empty">从左侧点击节点或分组加入（按住 Shift 可连续多选），加入后可直接上下拖拽调整顺序</div>
                  ) : (
                    cgSelectedNodes.map((name, idx) => {
                      const candidate = cgCandidateMap.get(name);
                      const typeInfo = proxyTypeBadge(candidate?.type, candidate?.isGroup);
                      const mult = extractMultiplier(name);
                      return (
                        <div
                          key={name}
                          draggable
                          className={`proxy-cg-selected-row draggable ${typeInfo.isGroup ? "is-group-row" : ""} ${cgDragIdx === idx ? "dragging" : ""} ${cgDropIdx === idx && cgDragIdx !== idx ? "drop-target" : ""}`}
                          onDragStart={(e) => {
                            setCgDragIdx(idx);
                            e.dataTransfer.effectAllowed = "move";
                            e.dataTransfer.setData("text/plain", String(idx));
                          }}
                          onDragOver={(e) => {
                            e.preventDefault();
                            e.dataTransfer.dropEffect = "move";
                            if (cgDropIdx !== idx) setCgDropIdx(idx);
                          }}
                          onDrop={(e) => {
                            e.preventDefault();
                            if (cgDragIdx !== null && cgDragIdx !== idx) {
                              setCgSelectedNodes((prev) => reorderList(prev, cgDragIdx, idx));
                            }
                            setCgDragIdx(null);
                            setCgDropIdx(null);
                          }}
                          onDragEnd={() => {
                            setCgDragIdx(null);
                            setCgDropIdx(null);
                          }}
                        >
                          <span className="proxy-drag-handle" title="拖拽调整顺序">
                            <GripVertical size={13} />
                          </span>
                          <span className="proxy-cg-rank">#{idx + 1}</span>
                          <span className="proxy-cg-row-main" title={name}>
                            <NodeLabel name={name} flagSize="xs" />
                            {typeInfo.isGroup ? (
                              <span className={`proxy-group-strategy-tag compact tone-${typeInfo.tone}`}>
                                <Layers size={10} />
                                {typeInfo.label}
                              </span>
                            ) : (
                              mult.value !== 1 && (
                                <em className={`proxy-mult-badge ${mult.value < 1 ? "low" : "high"}`}>{mult.label}</em>
                              )
                            )}
                          </span>
                          <div className="proxy-cg-row-ops">
                            <button
                              type="button"
                              className="icon-btn"
                              title="置顶"
                              disabled={idx === 0}
                              onClick={() => setCgSelectedNodes((prev) => reorderList(prev, idx, 0))}
                            >
                              <ArrowUpToLine size={12} />
                            </button>
                            <button
                              type="button"
                              className="icon-btn"
                              title="上移"
                              disabled={idx === 0}
                              onClick={() => setCgSelectedNodes((prev) => reorderList(prev, idx, idx - 1))}
                            >
                              <ArrowUp size={12} />
                            </button>
                            <button
                              type="button"
                              className="icon-btn"
                              title="下移"
                              disabled={idx === cgSelectedNodes.length - 1}
                              onClick={() => setCgSelectedNodes((prev) => reorderList(prev, idx, idx + 1))}
                            >
                              <ArrowDown size={12} />
                            </button>
                            <button
                              type="button"
                              className="icon-btn"
                              title="移除"
                              onClick={() => toggleCgNode(name)}
                            >
                              <X size={12} />
                            </button>
                          </div>
                        </div>
                      );
                    })
                  )}
                </div>
              </div>
            </div>

            <div className="modal-actions">
              {cgEditId ? (
                <button
                  type="button"
                  className="btn danger ghost"
                  disabled={Boolean(busy)}
                  onClick={() => setConfirmDeleteGroup({ id: cgEditId, name: cgName.trim() || cgEditingOrigName })}
                >
                  <Trash2 size={13} /> 删除分组
                </button>
              ) : (
                <span className="proxy-modal-hint">已选 {cgSelectedNodes.length} 个节点（保存后自动注入 Mihomo 运行态）</span>
              )}
              <span className="spacer" />
              <button className="btn ghost" onClick={() => setCgModalOpen(false)} disabled={Boolean(busy)}>
                取消
              </button>
              <button className="btn primary" onClick={() => void saveCustomGroup()} disabled={Boolean(busy)}>
                {busy ? <Loader2 size={14} className="spin" /> : null}
                保存分组
              </button>
            </div>
          </div>
        </div>
      )}

      {/* Upstream Group Compact Editor Modal (Nested above Group Manager!) */}
      {upstreamEdit && (
        <div
          className="modal-backdrop proxy-nested-backdrop"
          role="presentation"
          onMouseDown={(e) => {
            if (e.target === e.currentTarget && !busy) setUpstreamEdit(null);
          }}
        >
          <div className="modal proxy-modal" role="dialog" aria-modal="true" aria-labelledby="proxy-upstream-edit-title">
            <div className="modal-head">
              <div className="modal-head-copy">
                <h2 id="proxy-upstream-edit-title">编辑分组「{upstreamEdit.name}」</h2>
                <p className="proxy-modal-sub">自定义此订阅分组的出站策略、检测间隔与可选图标。</p>
              </div>
              <button className="icon-btn" aria-label="关闭" onClick={() => setUpstreamEdit(null)} disabled={Boolean(busy)}>
                <X size={15} />
              </button>
            </div>
            <div className="proxy-form">
              <div className="field">
                <span>分组图标（可选）</span>
                <div className="proxy-cg-name-row">
                  <GroupIconPicker
                    value={upstreamEdit.icon}
                    onChange={(icon) => setUpstreamEdit((cur) => (cur ? { ...cur, icon } : cur))}
                    disabled={Boolean(busy)}
                  />
                  <input value={upstreamEdit.name} disabled />
                </div>
              </div>
              <div className="field">
                <span>分组出站策略</span>
                <div className="proxy-seg">
                  {STRATEGY_OPTIONS.map((opt) => (
                    <button
                      key={opt.value}
                      type="button"
                      className={upstreamEdit.strategyMode === opt.value ? "on" : ""}
                      onClick={() =>
                        setUpstreamEdit((cur) => (cur ? { ...cur, strategyMode: opt.value } : cur))
                      }
                    >
                      {opt.label}
                    </button>
                  ))}
                </div>
              </div>
              <div className={`field ${upstreamEdit.strategyMode === "select" ? "is-disabled" : ""}`}>
                <span>检测间隔</span>
                <Select
                  ariaLabel="分组健康检测间隔"
                  value={String(upstreamEdit.interval)}
                  onChange={(v) =>
                    setUpstreamEdit((cur) => (cur ? { ...cur, interval: Number(v) || 60 } : cur))
                  }
                  options={FAILOVER_INTERVAL_OPTIONS}
                  disabled={upstreamEdit.strategyMode === "select"}
                />
              </div>
            </div>
            <div className="modal-actions">
              <span className="spacer" />
              <button className="btn ghost" onClick={() => setUpstreamEdit(null)} disabled={Boolean(busy)}>
                取消
              </button>
              <button className="btn primary" onClick={() => void saveUpstreamGroupEdit()} disabled={Boolean(busy)}>
                {busy ? <Loader2 size={14} className="spin" /> : null}
                保存设置
              </button>
            </div>
          </div>
        </div>
      )}

      {/* Delay Test Settings Modal */}
      {delayCfgOpen && (
        <div
          className="modal-backdrop"
          role="presentation"
          onMouseDown={(e) => {
            if (e.target === e.currentTarget && !busy) setDelayCfgOpen(false);
          }}
        >
          <div className="modal proxy-modal" role="dialog" aria-modal="true" aria-labelledby="proxy-delay-cfg-title">
            <div className="modal-head">
              <div className="modal-head-copy">
                <h2 id="proxy-delay-cfg-title">延迟测试设置</h2>
                <p className="proxy-modal-sub">配置节点延迟探测站点与左下角当前节点的自动刷新频率。</p>
              </div>
              <button className="icon-btn" aria-label="关闭" onClick={() => setDelayCfgOpen(false)} disabled={Boolean(busy)}>
                <X size={15} />
              </button>
            </div>
            <div className="proxy-form">
              <div className="field">
                <span>延迟测试站点（同时用于单节点测延迟与自动策略健康检测）</span>
                <Select
                  ariaLabel="延迟测试站点预设"
                  value={delayPreset}
                  onChange={setDelayPreset}
                  options={DELAY_TEST_URL_PRESETS.map((p) => ({ value: p.value, label: p.label }))}
                />
                <small className="proxy-delay-cfg-hint">
                  {DELAY_TEST_URL_PRESETS.find((p) => p.value === delayPreset)?.desc}
                </small>
              </div>
              {delayPreset === "__custom__" && (
                <label className="field">
                  <span>自定义测试 URL</span>
                  <input
                    autoFocus
                    value={delayCustomUrl}
                    onChange={(e) => setDelayCustomUrl(e.target.value)}
                    placeholder="https://www.gstatic.com/generate_204"
                  />
                </label>
              )}
              <div className="field">
                <span>左下角当前节点实时延迟刷新频率</span>
                <Select
                  ariaLabel="当前节点实时延迟刷新频率"
                  value={delayIntervalDraft}
                  onChange={setDelayIntervalDraft}
                  options={DELAY_AUTO_INTERVAL_OPTIONS}
                />
              </div>
            </div>
            <div className="modal-actions">
              <span className="spacer" />
              <button className="btn ghost" onClick={() => setDelayCfgOpen(false)} disabled={Boolean(busy)}>
                取消
              </button>
              <button className="btn primary" onClick={() => void saveDelaySettings()} disabled={Boolean(busy)}>
                {busy ? <Loader2 size={14} className="spin" /> : null}
                保存设置
              </button>
            </div>
          </div>
        </div>
      )}

      <ConfirmDialog
        compact
        danger
        open={Boolean(confirmDeleteGroup)}
        title={`删除自建分组「${confirmDeleteGroup?.name || ""}」？`}
        message="删除后仅移除该分组配置，不会删除订阅中的任何节点。"
        confirmLabel="确认删除"
        onCancel={() => setConfirmDeleteGroup(null)}
        onConfirm={() => {
          if (confirmDeleteGroup) void deleteCustomGroupConfirmed(confirmDeleteGroup);
        }}
      />
    </div>
  );
}
