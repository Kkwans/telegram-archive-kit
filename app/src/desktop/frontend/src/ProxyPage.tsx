import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  Activity,
  Check,
  Download,
  Edit3,
  FileUp,
  FolderOpen,
  Globe,
  Layers,
  Loader2,
  MoreVertical,
  Network,
  Plus,
  RefreshCw,
  Search,
  ShieldCheck,
  Trash2,
  Wifi,
  X,
  Zap,
} from "lucide-react";
import { call } from "./rpc";
import { bytes } from "./format";
import { Select } from "./Select";
import type { ProxyEgress, ProxyProfile, ProxyStatus, ToastKind } from "./types";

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

export function ProxyPage({
  toast,
  pickYAML,
  pickExe,
}: {
  toast: (text: string, kind?: ToastKind | boolean) => void;
  pickYAML: () => Promise<string>;
  pickExe: () => Promise<string>;
}) {
  const [status, setStatus] = useState<ProxyStatus | null>(null);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState("");
  const [tab, setTab] = useState<"nodes" | "profiles">("profiles");
  const [activeGroup, setActiveGroup] = useState("");
  const [nodeQuery, setNodeQuery] = useState("");
  const [onlyAvailable, setOnlyAvailable] = useState(false);
  const [testingNodes, setTestingNodes] = useState<Set<string>>(new Set());
  const [testingGroup, setTestingGroup] = useState(false);
  const [delays, setDelays] = useState<Record<string, number>>({});
  const [egress, setEgress] = useState<ProxyEgress | null>(null);
  const [checkingEgress, setCheckingEgress] = useState(false);

  // Add/Edit Profile Modal
  const [modalMode, setModalMode] = useState<"add" | "edit" | null>(null);
  const [editId, setEditId] = useState("");
  const [formName, setFormName] = useState("");
  const [formUrl, setFormUrl] = useState("");
  const [formUseProxy, setFormUseProxy] = useState(false);
  const [menuProfileId, setMenuProfileId] = useState("");
  const menuRef = useRef<HTMLDivElement | null>(null);

  const applyStatus = useCallback((next: ProxyStatus) => {
    setStatus(next);
    setDelays((prev) => {
      const merged = { ...prev };
      for (const g of next.groups || []) {
        for (const n of g.nodes || []) {
          if (n.delay !== 0) merged[n.name] = n.delay;
        }
      }
      return merged;
    });
    setActiveGroup((prev) => {
      if (prev && next.groups?.some((g) => g.name === prev)) return prev;
      if (next.activeGroup && next.groups?.some((g) => g.name === next.activeGroup)) return next.activeGroup;
      return next.groups?.[0]?.name || "";
    });
    if (next.running && (next.groups?.length || 0) > 0) {
      setTab((prev) => (prev === "profiles" && next.profiles.length > 0 ? prev : prev));
    }
  }, []);

  const refresh = useCallback(async (initial = false) => {
    try {
      const next = await call<ProxyStatus>("proxyStatus");
      applyStatus(next);
      if (initial && next.running && (next.groups?.length || 0) > 0) {
        setTab("nodes");
      }
    } catch (e) {
      toast((e as Error).message, "error");
    } finally {
      setLoading(false);
    }
  }, [applyStatus, toast]);

  useEffect(() => {
    void refresh(true);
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

  const toggleEnabled = async (nextEnabled: boolean) => {
    setBusy(nextEnabled ? "正在启动独立代理核心…" : "正在停止独立代理…");
    try {
      const res = await call<ProxyStatus>("proxySetEnabled", { enabled: nextEnabled });
      applyStatus(res);
      setEgress(null);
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
    setBusy("正在切换代理配置…");
    try {
      const res = await call<ProxyStatus>("proxySelectProfile", { id });
      applyStatus(res);
      setEgress(null);
      toast(`已切换到配置「${res.activeProfileName}」`, "success");
    } catch (e) {
      toast((e as Error).message, "error");
    } finally {
      setBusy("");
    }
  };

  const updateProfile = async (p: ProxyProfile) => {
    setMenuProfileId("");
    setBusy(`正在更新订阅「${p.name}」…`);
    try {
      const res = await call<ProxyStatus>("proxyUpdateProfile", {
        id: p.id,
        useProxy: status?.subscriptionUseProxy,
      });
      applyStatus(res);
      toast(`订阅「${p.name}」已更新（${res.profiles.find((x) => x.id === p.id)?.nodeCount ?? 0} 个节点）`, "success");
    } catch (e) {
      toast((e as Error).message, "error");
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
      applyStatus(res);
      setEgress(null);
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

  const toggleSubUseProxy = async (checked: boolean) => {
    try {
      const res = await call<ProxyStatus>("proxySetInterface", {
        interfaceMode: status?.interfaceMode || "auto",
        interfaceName: status?.interfaceName || "",
        subscriptionUseProxy: checked,
      });
      applyStatus(res);
    } catch (e) {
      toast((e as Error).message, "error");
    }
  };

  const selectNode = async (group: string, node: string) => {
    try {
      const res = await call<ProxyStatus>("proxySelectNode", { group, node });
      applyStatus(res);
      setEgress(null);
      toast(`已切换节点：${node}`, "success");
    } catch (e) {
      toast((e as Error).message, "error");
    }
  };

  const testNode = async (node: string, e: React.MouseEvent) => {
    e.stopPropagation();
    setTestingNodes((prev) => new Set(prev).add(node));
    try {
      const res = await call<{ node: string; delay: number }>("proxyTestDelay", { node });
      setDelays((prev) => ({ ...prev, [res.node]: res.delay }));
    } catch (err) {
      toast((err as Error).message, "error");
    } finally {
      setTestingNodes((prev) => {
        const next = new Set(prev);
        next.delete(node);
        return next;
      });
    }
  };

  const testCurrentGroup = async () => {
    if (!activeGroup) return;
    setTestingGroup(true);
    try {
      const res = await call<{ delays: Record<string, number> }>("proxyTestGroup", { group: activeGroup });
      setDelays((prev) => ({ ...prev, ...(res.delays || {}) }));
      toast(`已完成「${activeGroup}」全组测速`, "success");
    } catch (e) {
      toast((e as Error).message, "error");
    } finally {
      setTestingGroup(false);
    }
  };

  const checkEgress = async () => {
    setCheckingEgress(true);
    try {
      const res = await call<ProxyEgress>("proxyCheckEgress");
      setEgress(res);
      if (res.ok) {
        toast(`出口验证成功：${res.ip}（${res.country || "未知地区"}）`, "success");
      } else {
        toast(res.error || "出口验证失败", "error");
      }
    } catch (e) {
      toast((e as Error).message, "error");
    } finally {
      setCheckingEgress(false);
    }
  };

  const interfaceValue =
    status?.interfaceMode === "system"
      ? "__system__"
      : status?.interfaceMode === "manual" && status.interfaceName
      ? status.interfaceName
      : "__auto__";

  const interfaceOptions = useMemo(() => {
    const autoLabel = status?.resolvedInterface && status.interfaceMode === "auto"
      ? `自动探测物理网卡（${status.resolvedInterface} · 绕过外部 TUN）`
      : "自动探测物理网卡（绕过外部 TUN）";
    const opts = [{ value: "__auto__", label: autoLabel }];
    for (const nic of status?.interfaces || []) {
      if (!nic.physical) continue;
      opts.push({
        value: nic.name,
        label: `${nic.name}${nic.ipv4 ? ` (${nic.ipv4})` : ""}${nic.preferred ? " · 推荐" : ""}`,
      });
    }
    opts.push({ value: "__system__", label: "不绑定网卡（跟随 Windows 系统路由）" });
    return opts;
  }, [status]);

  const currentGroupObj = useMemo(
    () => status?.groups?.find((g) => g.name === activeGroup) || status?.groups?.[0] || null,
    [status?.groups, activeGroup]
  );

  const visibleNodes = useMemo(() => {
    const list = currentGroupObj?.nodes || [];
    const q = nodeQuery.trim().toLowerCase();
    return list.filter((n) => {
      if (q && !n.name.toLowerCase().includes(q) && !n.type.toLowerCase().includes(q)) return false;
      if (onlyAvailable) {
        const d = delays[n.name] ?? n.delay;
        if (d <= 0) return false;
      }
      return true;
    });
  }, [currentGroupObj, nodeQuery, onlyAvailable, delays]);

  if (loading && !status) {
    return (
      <div className="page proxy-page">
        <div className="state-box">
          <Loader2 size={20} className="spin" />
          <p>正在读取独立代理状态…</p>
        </div>
      </div>
    );
  }

  return (
    <div className="page proxy-page">
      <div className="page-head">
        <div>
          <h1>网络代理</h1>
          <p className="sub">
            TAK 独立内置 Mihomo 代理，绑定物理网卡直出，与外部 FlClash / 系统代理 / TUN 完全隔离，仅接管 TAK 下载与在线请求。
          </p>
        </div>
        <div className="page-actions">
          <button className="btn ghost" onClick={() => void refresh(false)} disabled={Boolean(busy)}>
            <RefreshCw size={14} /> 刷新
          </button>
          <button className="btn primary" onClick={openAddModal} disabled={Boolean(busy)}>
            <Plus size={14} /> 添加配置
          </button>
        </div>
      </div>

      {/* Hero status & control bar */}
      <section className={`panel proxy-hero ${status?.running ? "is-running" : ""}`}>
        <div className="proxy-hero-top">
          <div className="proxy-hero-main">
            <div className={`proxy-status-orb ${status?.running ? "on" : "off"}`}>
              <ShieldCheck size={20} />
            </div>
            <div>
              <div className="proxy-hero-title">
                <h2>{status?.running ? "独立代理运行中" : "独立代理未开启"}</h2>
                {status?.running && status.mixedPort ? (
                  <span className="pill ok">SOCKS5 127.0.0.1:{status.mixedPort}</span>
                ) : (
                  <span className="pill">当前走常规网络 / 手动代理</span>
                )}
              </div>
              <p className="proxy-hero-sub">
                {status?.running
                  ? `当前配置：${status.activeProfileName || "—"} · 出口节点：${status.activeNode || "默认"} · 出口网卡：${status.resolvedInterface || "跟随系统"}`
                  : status?.coreInstalled
                  ? `已就绪核心：${status.coreVersion || "Mihomo"}（开启后仅影响 TAK，不改 Windows 系统代理）`
                  : "尚未安装 Mihomo 核心，请一键下载官方核心或导入本地 mihomo.exe"}
              </p>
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
              <>
                <button
                  className="btn ghost"
                  onClick={() => void checkEgress()}
                  disabled={!status.running || checkingEgress || Boolean(busy)}
                  data-tip="通过 TAK 内置代理探测真实出口 IP 与 Telegram DC 延迟"
                >
                  {checkingEgress ? <Loader2 size={14} className="spin" /> : <Globe size={14} />}
                  验证出口 IP
                </button>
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
              </>
            )}
          </div>
        </div>

        <div className="proxy-hero-controls">
          <div className="proxy-nic-picker">
            <span className="proxy-control-label">
              <Wifi size={13} /> 独立出站网卡
            </span>
            <Select
              ariaLabel="选择物理出口网卡"
              value={interfaceValue}
              onChange={(v) => void changeInterface(v)}
              options={interfaceOptions}
            />
          </div>
          <label className="proxy-check">
            <input
              type="checkbox"
              checked={Boolean(status?.subscriptionUseProxy)}
              onChange={(e) => void toggleSubUseProxy(e.target.checked)}
            />
            <span>通过代理拉取/更新订阅</span>
          </label>
          {status?.coreInstalled && (
            <button className="btn sm ghost" onClick={() => void importLocalCore()} disabled={Boolean(busy)}>
              <FileUp size={12} /> 替换核心
            </button>
          )}
        </div>

        {busy && (
          <div className="proxy-inline-status">
            <Loader2 size={14} className="spin" />
            <span>{busy}</span>
          </div>
        )}
        {!busy && status?.lastError && (
          <div className="proxy-inline-error" role="alert">
            <span>{status.lastError}</span>
          </div>
        )}
        {egress && (
          <div className={`proxy-egress-banner ${egress.ok ? "ok" : "bad"}`}>
            {egress.ok ? (
              <>
                <Activity size={15} />
                <span>
                  <strong>独立代理出口已验证：</strong>
                  <code>{egress.ip}</code> · {[egress.country, egress.region, egress.city].filter(Boolean).join(" / ") || "未知地区"}
                  {egress.org ? ` · ${egress.org}` : ""}
                  {egress.telegramMs ? ` · Telegram DC2 ${egress.telegramMs} ms` : ""}
                  {egress.interfaceName ? ` · 经物理网卡 ${egress.interfaceName} 直出` : ""}
                </span>
              </>
            ) : (
              <span>{egress.error}</span>
            )}
            <button className="icon-btn" aria-label="关闭验证结果" onClick={() => setEgress(null)}>
              <X size={13} />
            </button>
          </div>
        )}
      </section>

      {/* Main workspace switch: Nodes vs Profiles */}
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
        </div>

        {tab === "nodes" && status?.running && (
          <div className="proxy-node-toolbar">
            <div className="media-search">
              <Search size={13} />
              <input
                value={nodeQuery}
                onChange={(e) => setNodeQuery(e.target.value)}
                placeholder="筛选节点名或协议…"
              />
              {nodeQuery && (
                <button className="media-search-clear" aria-label="清除搜索" onClick={() => setNodeQuery("")}>
                  <X size={12} />
                </button>
              )}
            </div>
            <label className="proxy-check compact">
              <input type="checkbox" checked={onlyAvailable} onChange={(e) => setOnlyAvailable(e.target.checked)} />
              <span>仅看可用</span>
            </label>
            <button
              className="btn sm primary"
              onClick={() => void testCurrentGroup()}
              disabled={testingGroup || !currentGroupObj}
            >
              {testingGroup ? <Loader2 size={13} className="spin" /> : <Zap size={13} />}
              全组测速
            </button>
          </div>
        )}
      </div>

      {/* Profiles Grid (FlClash Fig 1 style) */}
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
                            <Check size={11} /> 当前
                          </span>
                        )}
                      </div>
                      <div
                        className="proxy-profile-menu-wrap"
                        ref={menuProfileId === p.id ? menuRef : undefined}
                        onClick={(e) => e.stopPropagation()}
                      >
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
                        <div className="proxy-usage-bar">
                          <span style={{ width: `${pct}%` }} />
                        </div>
                        <div className="proxy-usage-meta">
                          <span>
                            {bytes(used)} / {bytes(total)} · {formatExpire(p.usage.expire)}
                          </span>
                        </div>
                      </div>
                    ) : (
                      <div className="proxy-usage-meta muted">
                        <span>{p.nodeCount} 个节点 · {p.source === "file" ? "本地 YAML" : "订阅配置"}</span>
                      </div>
                    )}

                    <div className="proxy-profile-foot">
                      <span>{formatRelativeTime(p.updatedAt)}</span>
                      {p.selectedNode && <span className="proxy-profile-node" title={p.selectedNode}>{p.selectedNode}</span>}
                    </div>
                    {p.lastError && <div className="proxy-card-err">{p.lastError}</div>}
                  </div>
                );
              })}
            </div>
          )}
        </section>
      )}

      {/* Nodes Grid (FlClash Fig 2 style) */}
      {tab === "nodes" && (
        <section className="proxy-nodes-section">
          {!status?.running ? (
            <div className="panel state-box proxy-empty">
              <Network size={28} />
              <h3>独立代理尚未启动</h3>
              <p>
                {status?.profiles?.length
                  ? "点击上方开关启用独立代理后，即可在此按代理组测速并一键切换节点。"
                  : "请先在「订阅配置」页导入至少一个 Clash 订阅配置，然后开启独立代理。"}
              </p>
              <div className="row-actions">
                {status?.profiles?.length ? (
                  <button className="btn primary" onClick={() => void toggleEnabled(true)} disabled={!status.coreInstalled || Boolean(busy)}>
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
              {status.groups && status.groups.length > 0 && (
                <div className="proxy-group-tabs" role="tablist" aria-label="代理组">
                  {status.groups.map((g) => (
                    <button
                      key={g.name}
                      role="tab"
                      aria-selected={currentGroupObj?.name === g.name}
                      className={`proxy-group-tab ${currentGroupObj?.name === g.name ? "active" : ""}`}
                      onClick={() => setActiveGroup(g.name)}
                    >
                      <span>{g.name}</span>
                      <small>{g.nodes.length}</small>
                    </button>
                  ))}
                </div>
              )}

              {visibleNodes.length === 0 ? (
                <div className="panel state-box">
                  <p>当前筛选下没有匹配的节点。</p>
                </div>
              ) : (
                <div className="proxy-node-grid">
                  {visibleNodes.map((n) => {
                    const isSelected = status.activeNode === n.name || currentGroupObj?.now === n.name;
                    const delay = delays[n.name] ?? n.delay ?? 0;
                    const testing = testingNodes.has(n.name);
                    const tone = delayTone(delay);
                    return (
                      <div
                        key={n.name}
                        role="button"
                        tabIndex={0}
                        className={`proxy-node-card ${isSelected ? "active" : ""}`}
                        onClick={() => void selectNode(currentGroupObj?.name || "", n.name)}
                        onKeyDown={(e) => {
                          if (e.key === "Enter" || e.key === " ") {
                            e.preventDefault();
                            void selectNode(currentGroupObj?.name || "", n.name);
                          }
                        }}
                      >
                        <div className="proxy-node-title" title={n.name}>
                          <span>{n.name}</span>
                          {isSelected && <Check size={13} className="proxy-node-check" />}
                        </div>
                        <div className="proxy-node-foot">
                          <span className="proxy-node-type">{n.type || "Proxy"}</span>
                          <button
                            type="button"
                            className={`proxy-delay tone-${tone}`}
                            title="点击单独测速"
                            onClick={(e) => void testNode(n.name, e)}
                          >
                            {testing ? (
                              <Loader2 size={11} className="spin" />
                            ) : delay > 0 ? (
                              `${delay} ms`
                            ) : delay < 0 ? (
                              "超时"
                            ) : (
                              "测速"
                            )}
                          </button>
                        </div>
                      </div>
                    );
                  })}
                </div>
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
              <h2 id="proxy-modal-title">{modalMode === "add" ? "添加代理配置" : "编辑代理配置"}</h2>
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
                <label className="proxy-check">
                  <input
                    type="checkbox"
                    checked={formUseProxy}
                    onChange={(e) => setFormUseProxy(e.target.checked)}
                  />
                  <span>通过代理拉取此订阅（机场域名直连不通时勾选）</span>
                </label>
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
    </div>
  );
}
