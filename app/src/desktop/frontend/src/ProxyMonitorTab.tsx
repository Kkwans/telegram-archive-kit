import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  Activity,
  ArrowDownToLine,
  ArrowUpFromLine,
  BarChart3,
  Calendar,
  Clock,
  Layers,
  Network,
  RefreshCw,
  Scale,
  Server,
  Trash2,
} from "lucide-react";
import { call } from "./rpc";
import { bytes } from "./format";
import { Select } from "./Select";
import { buildSmoothAreaPath, buildSmoothLinePath, pickSteppedRateCeiling } from "./chartUtils";
import {
  CountryFlag,
  extractCountryCode,
  formatMultiplierLabel,
  stripFlagEmoji,
} from "./proxyMeta";
import type {
  ProxyStatus,
  ToastKind,
  TrafficRealtimeDTO,
  TrafficSummaryDTO,
} from "./types";

const WINDOW_PRESETS = [
  { value: 300, label: "5 分钟" },
  { value: 900, label: "15 分钟" },
  { value: 1800, label: "30 分钟" },
  { value: 3600, label: "1 小时" },
  { value: 7200, label: "2 小时" },
];

const RANGE_PRESETS: Array<{ value: "today" | "7d" | "30d" | "all" | "custom"; label: string }> = [
  { value: "today", label: "今天" },
  { value: "7d", label: "近 7 天" },
  { value: "30d", label: "近 30 天" },
  { value: "all", label: "全部" },
  { value: "custom", label: "自定义" },
];

type SummaryView = "overview" | "nodes" | "profiles" | "groups";

function fmtRate(bps: number): string {
  if (!Number.isFinite(bps) || bps <= 0) return "0 B/s";
  if (bps < 1024) return `${Math.round(bps)} B/s`;
  if (bps < 1024 * 1024) {
    const kb = bps / 1024;
    return `${Number.isInteger(kb) || kb >= 100 ? Math.round(kb) : kb.toFixed(1)} KB/s`;
  }
  const mb = bps / (1024 * 1024);
  return `${Number.isInteger(mb) || mb >= 100 ? mb.toFixed(0) : mb >= 10 ? mb.toFixed(1) : mb.toFixed(2)} MB/s`;
}

function fmtClock(unixSec: number): string {
  if (!unixSec) return "—";
  const d = new Date(unixSec * 1000);
  const p = (n: number) => String(n).padStart(2, "0");
  return `${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}`;
}

function toDatetimeLocalValue(d: Date): string {
  const p = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}T${p(d.getHours())}:${p(d.getMinutes())}`;
}

export function ProxyMonitorTab({
  status,
  toast,
}: {
  status: ProxyStatus;
  toast: (text: string, kind?: ToastKind | boolean) => void;
}) {
  // Module 1: Realtime curve state
  const [windowSec, setWindowSec] = useState(300);
  const [realtime, setRealtime] = useState<TrafficRealtimeDTO | null>(null);
  const [rtHoverIdx, setRtHoverIdx] = useState<number | null>(null);
  const rtSvgRef = useRef<SVGSVGElement | null>(null);
  const rtCeilingRef = useRef<number>(256 * 1024);

  // Module 2: Summary analytics state
  const [preset, setPreset] = useState<"today" | "7d" | "30d" | "all" | "custom">("today");
  const [customStart, setCustomStart] = useState(() => {
    const d = new Date();
    d.setHours(0, 0, 0, 0);
    return toDatetimeLocalValue(d);
  });
  const [customEnd, setCustomEnd] = useState(() => toDatetimeLocalValue(new Date()));
  const [profileFilter, setProfileFilter] = useState("");
  const [groupFilter, setGroupFilter] = useState("");
  const [summaryView, setSummaryView] = useState<SummaryView>("overview");
  const [summary, setSummary] = useState<TrafficSummaryDTO | null>(null);
  const [trendHoverIdx, setTrendHoverIdx] = useState<number | null>(null);
  const [loadingSum, setLoadingSum] = useState(false);

  const fetchRealtime = useCallback(async () => {
    try {
      const res = await call<TrafficRealtimeDTO>("proxyTrafficRealtime", { windowSeconds: windowSec });
      setRealtime(res);
    } catch {
      // ignore transient poll error
    }
  }, [windowSec]);

  const fetchSummary = useCallback(async () => {
    setLoadingSum(true);
    try {
      const payload: Record<string, unknown> = {
        preset,
        profileId: profileFilter,
        groupName: groupFilter,
      };
      if (preset === "custom") {
        const sMs = Date.parse(customStart);
        const eMs = Date.parse(customEnd);
        if (Number.isFinite(sMs)) payload.startTs = Math.floor(sMs / 1000);
        if (Number.isFinite(eMs)) payload.endTs = Math.floor(eMs / 1000) + 59;
      }
      const res = await call<TrafficSummaryDTO>("proxyTrafficSummary", payload);
      setSummary(res);
    } catch (e) {
      toast((e as Error).message, "error");
    } finally {
      setLoadingSum(false);
    }
  }, [preset, customStart, customEnd, profileFilter, groupFilter, toast]);

  useEffect(() => {
    void fetchRealtime();
    const timer = window.setInterval(() => void fetchRealtime(), 1000);
    return () => window.clearInterval(timer);
  }, [fetchRealtime]);

  useEffect(() => {
    void fetchSummary();
    const timer = window.setInterval(() => void fetchSummary(), 15_000);
    return () => window.clearInterval(timer);
  }, [fetchSummary]);

  const clearHistory = async () => {
    try {
      await call("proxyTrafficClear");
      toast("已清空历史流量统计记录", "info");
      void fetchRealtime();
      void fetchSummary();
    } catch (e) {
      toast((e as Error).message, "error");
    }
  };

  // Realtime SVG Chart geometry (smooth spline + hysteresis stepped Y-axis)
  const rtPoints = realtime?.points || [];
  const rtChart = useMemo(() => {
    const W = 780;
    const H = 220;
    const padL = 64;
    const padR = 16;
    const padT = 18;
    const padB = 26;
    const innerW = W - padL - padR;
    const innerH = H - padT - padB;
    const baseY = padT + innerH;

    let peakVal = 0;
    for (const p of rtPoints) {
      if (p.downBps > peakVal) peakVal = p.downBps;
      if (p.upBps > peakVal) peakVal = p.upBps;
    }
    const maxVal = pickSteppedRateCeiling(peakVal, 64 * 1024, rtCeilingRef.current);
    rtCeilingRef.current = maxVal;

    const count = Math.max(2, rtPoints.length);
    const xOf = (i: number) => padL + (i / (count - 1)) * innerW;
    const yOf = (bps: number) => baseY - Math.min(1, Math.max(0, bps / maxVal)) * innerH;

    // Gentle 3-point weighted visual smoothing (0.2 / 0.6 / 0.2) keeps curves
    // organic while preserving real peaks and exact tooltip values.
    const smoothAt = (arr: typeof rtPoints, i: number, pick: (p: (typeof rtPoints)[number]) => number) => {
      const c = pick(arr[i]);
      if (i === 0 || i === arr.length - 1) return c;
      return pick(arr[i - 1]) * 0.2 + c * 0.6 + pick(arr[i + 1]) * 0.2;
    };

    const dnPts = rtPoints.map((_, i) => ({ x: xOf(i), y: yOf(smoothAt(rtPoints, i, (p) => p.downBps)) }));
    const upPts = rtPoints.map((_, i) => ({ x: xOf(i), y: yOf(smoothAt(rtPoints, i, (p) => p.upBps)) }));

    const dnLine = buildSmoothLinePath(dnPts, padT, baseY);
    const dnArea = buildSmoothAreaPath(dnPts, baseY, padT, baseY);
    const upLine = buildSmoothLinePath(upPts, padT, baseY);
    const upArea = buildSmoothAreaPath(upPts, baseY, padT, baseY);

    const yTicks = [0, 0.25, 0.5, 0.75, 1].map((r) => ({
      y: padT + innerH * (1 - r),
      label: fmtRate(maxVal * r),
    }));

    return { W, H, padL, padR, padT, padB, innerW, innerH, xOf, yOf, dnLine, dnArea, upLine, upArea, yTicks };
  }, [rtPoints]);

  const onRtMouseMove = (e: React.MouseEvent<SVGSVGElement>) => {
    if (rtPoints.length < 2 || !rtSvgRef.current) return;
    const rect = rtSvgRef.current.getBoundingClientRect();
    const relX = ((e.clientX - rect.left) / rect.width) * rtChart.W;
    const ratio = Math.max(0, Math.min(1, (relX - rtChart.padL) / rtChart.innerW));
    const idx = Math.round(ratio * (rtPoints.length - 1));
    setRtHoverIdx(Math.max(0, Math.min(rtPoints.length - 1, idx)));
  };

  const rtHovered = rtHoverIdx !== null && rtPoints[rtHoverIdx] ? rtPoints[rtHoverIdx] : null;
  const activeNode = realtime?.activeNode || status.effectiveNode || status.activeNode || "";
  const activeCode = extractCountryCode(activeNode);

  const profileOptions = useMemo(() => {
    const opts = [{ value: "", label: "全部订阅配置" }];
    for (const p of summary?.profiles || []) {
      opts.push({ value: p, label: p });
    }
    return opts;
  }, [summary?.profiles]);

  const groupOptions = useMemo(() => {
    const opts = [{ value: "", label: "全部分组" }];
    for (const g of summary?.groups || []) {
      opts.push({ value: g, label: stripFlagEmoji(g) || g });
    }
    return opts;
  }, [summary?.groups]);

  const trend = summary?.trend || [];
  const trendMax = useMemo(() => {
    let m = 1;
    for (const t of trend) {
      if (t.raw > m) m = t.raw;
      if (t.billed > m) m = t.billed;
    }
    return m;
  }, [trend]);

  return (
    <div className="proxy-monitor-wrap">
      {/* MODULE 1: Real-time Upload & Download Traffic Curve */}
      <section className="panel proxy-chart-card">
        <div className="proxy-monitor-rt-head">
          <div className="proxy-monitor-rt-title">
            <div className="proxy-monitor-live-row">
              <span className={`proxy-live-dot ${status.running ? "on" : ""}`} />
              <h3>实时流量曲线</h3>
              {activeNode && (
                <span className="proxy-monitor-node-pill">
                  {activeCode && <CountryFlag code={activeCode} size="xs" />}
                  <span>{stripFlagEmoji(activeNode)}</span>
                  <em className={`proxy-mult-badge ${(realtime?.activeMultiplier || 1) < 1 ? "low" : (realtime?.activeMultiplier || 1) > 1 ? "high" : "neutral"}`}>
                    {formatMultiplierLabel(realtime?.activeMultiplier || 1)}
                  </em>
                </span>
              )}
            </div>
            <div className="proxy-monitor-live-rates">
              <span className="rate-dl">
                <ArrowDownToLine size={13} /> 下载 <b>{fmtRate(realtime?.currentDownBps || 0)}</b>
              </span>
              <span className="rate-ul">
                <ArrowUpFromLine size={13} /> 上传 <b>{fmtRate(realtime?.currentUpBps || 0)}</b>
              </span>
              <span className="rate-muted">
                窗口累计：原始 {bytes((realtime?.windowRawDown || 0) + (realtime?.windowRawUp || 0))} · 折算 {bytes(realtime?.windowBilled || 0)}
              </span>
            </div>
          </div>

          <div className="proxy-monitor-rt-controls">
            <div className="proxy-seg" role="radiogroup" aria-label="实时曲线时间窗口">
              {WINDOW_PRESETS.map((w) => (
                <button
                  key={w.value}
                  type="button"
                  role="radio"
                  aria-checked={windowSec === w.value}
                  className={windowSec === w.value ? "on" : ""}
                  onClick={() => setWindowSec(w.value)}
                >
                  {w.label}
                </button>
              ))}
            </div>
          </div>
        </div>

        <div className="proxy-chart-stage">
          {rtPoints.length < 2 ? (
            <div className="proxy-chart-empty">
              <Activity size={18} />
              <span>{status.running ? "正在采集实时流量样本…" : "独立代理未启动，启动后自动开始采集 TAK 内部流量"}</span>
            </div>
          ) : (
            <>
              <svg
                ref={rtSvgRef}
                className="proxy-svg-chart"
                viewBox={`0 0 ${rtChart.W} ${rtChart.H}`}
                preserveAspectRatio="none"
                onMouseMove={onRtMouseMove}
                onMouseLeave={() => setRtHoverIdx(null)}
              >
                <defs>
                  <linearGradient id="rtDnGrad" x1="0" y1="0" x2="0" y2="1">
                    <stop offset="0%" stopColor="var(--accent)" stopOpacity="0.26" />
                    <stop offset="100%" stopColor="var(--accent)" stopOpacity="0.01" />
                  </linearGradient>
                  <linearGradient id="rtUpGrad" x1="0" y1="0" x2="0" y2="1">
                    <stop offset="0%" stopColor="var(--ok)" stopOpacity="0.22" />
                    <stop offset="100%" stopColor="var(--ok)" stopOpacity="0.01" />
                  </linearGradient>
                </defs>
                {rtChart.yTicks.map((t, i) => (
                  <g key={i}>
                    <line
                      x1={rtChart.padL}
                      x2={rtChart.W - rtChart.padR}
                      y1={t.y}
                      y2={t.y}
                      className="proxy-chart-grid"
                    />
                    <text x={rtChart.padL - 8} y={t.y + 3.5} textAnchor="end" className="proxy-chart-axis">
                      {t.label}
                    </text>
                  </g>
                ))}
                {rtChart.dnArea && <path d={rtChart.dnArea} fill="url(#rtDnGrad)" />}
                {rtChart.dnLine && <path d={rtChart.dnLine} fill="none" stroke="var(--accent)" strokeWidth="2" />}
                {rtChart.upArea && <path d={rtChart.upArea} fill="url(#rtUpGrad)" />}
                {rtChart.upLine && <path d={rtChart.upLine} fill="none" stroke="var(--ok)" strokeWidth="1.8" />}
                {rtHovered && rtHoverIdx !== null && (
                  <g>
                    <line
                      x1={rtChart.xOf(rtHoverIdx)}
                      x2={rtChart.xOf(rtHoverIdx)}
                      y1={rtChart.padT}
                      y2={rtChart.H - rtChart.padB}
                      className="proxy-chart-cursor"
                    />
                    <circle
                      cx={rtChart.xOf(rtHoverIdx)}
                      cy={rtChart.yOf(rtHovered.downBps)}
                      r="4"
                      fill="var(--accent)"
                      stroke="var(--surface)"
                      strokeWidth="2"
                    />
                    <circle
                      cx={rtChart.xOf(rtHoverIdx)}
                      cy={rtChart.yOf(rtHovered.upBps)}
                      r="3.8"
                      fill="var(--ok)"
                      stroke="var(--surface)"
                      strokeWidth="2"
                    />
                  </g>
                )}
                <text x={rtChart.padL} y={rtChart.H - 6} className="proxy-chart-axis">
                  {fmtClock(rtPoints[0].ts)}
                </text>
                <text x={rtChart.padL + rtChart.innerW / 2} y={rtChart.H - 6} textAnchor="middle" className="proxy-chart-axis">
                  {fmtClock(rtPoints[Math.floor(rtPoints.length / 2)].ts)}
                </text>
                <text x={rtChart.W - rtChart.padR} y={rtChart.H - 6} textAnchor="end" className="proxy-chart-axis">
                  {fmtClock(rtPoints[rtPoints.length - 1].ts)}
                </text>
              </svg>

              {rtHovered && rtHoverIdx !== null && (
                <div
                  className="proxy-chart-tooltip"
                  style={{
                    left: `${Math.min(70, Math.max(8, (rtChart.xOf(rtHoverIdx) / rtChart.W) * 100))}%`,
                  }}
                >
                  <div className="proxy-tt-head">
                    <strong>{fmtClock(rtHovered.ts)}</strong>
                    <span>{formatMultiplierLabel(rtHovered.multiplier || 1)}</span>
                  </div>
                  <div className="proxy-tt-row">
                    <span><i className="dot dl" /> 下载</span>
                    <b>{fmtRate(rtHovered.downBps)}</b>
                  </div>
                  <div className="proxy-tt-row">
                    <span><i className="dot ul" /> 上传</span>
                    <b>{fmtRate(rtHovered.upBps)}</b>
                  </div>
                  {rtHovered.nodeName && (
                    <div className="proxy-tt-foot">{stripFlagEmoji(rtHovered.nodeName)}</div>
                  )}
                </div>
              )}
            </>
          )}
        </div>
      </section>

      {/* MODULE 2: Historical Multi-Dimensional Traffic Summary */}
      <section className="panel proxy-summary-section">
        <div className="proxy-summary-toolbar">
          <div className="proxy-summary-toolbar-left">
            <h3 className="proxy-summary-title"><BarChart3 size={15} /> 流量汇总与倍率统计</h3>
            <div className="proxy-seg" role="radiogroup" aria-label="汇总时间范围">
              {RANGE_PRESETS.map((r) => (
                <button
                  key={r.value}
                  type="button"
                  role="radio"
                  aria-checked={preset === r.value}
                  className={preset === r.value ? "on" : ""}
                  onClick={() => setPreset(r.value)}
                >
                  {r.label}
                </button>
              ))}
            </div>
          </div>

          <div className="proxy-summary-toolbar-right">
            {(summary?.profiles?.length || 0) > 0 && (
              <div className="proxy-filter-select">
                <Select
                  ariaLabel="按订阅筛选"
                  value={profileFilter}
                  onChange={setProfileFilter}
                  options={profileOptions}
                />
              </div>
            )}
            {(summary?.groups?.length || 0) > 0 && (
              <div className="proxy-filter-select">
                <Select
                  ariaLabel="按分组筛选"
                  value={groupFilter}
                  onChange={setGroupFilter}
                  options={groupOptions}
                />
              </div>
            )}
            <button
              type="button"
              className="icon-btn"
              aria-label="刷新统计"
              data-tip="刷新统计"
              onClick={() => void fetchSummary()}
            >
              <RefreshCw size={13} className={loadingSum ? "spin" : ""} />
            </button>
            <button
              type="button"
              className="icon-btn"
              aria-label="清空流量记录"
              data-tip="清空流量统计记录"
              onClick={() => void clearHistory()}
            >
              <Trash2 size={13} />
            </button>
          </div>
        </div>

        {preset === "custom" && (
          <div className="proxy-custom-range-bar">
            <span className="proxy-control-label"><Calendar size={13} /> 自定义时间范围（精确到分钟）</span>
            <input
              type="datetime-local"
              value={customStart}
              onChange={(e) => setCustomStart(e.target.value)}
              aria-label="开始时间"
            />
            <span className="proxy-sep">至</span>
            <input
              type="datetime-local"
              value={customEnd}
              onChange={(e) => setCustomEnd(e.target.value)}
              aria-label="结束时间"
            />
            <button type="button" className="btn sm primary" onClick={() => void fetchSummary()}>
              查询
            </button>
          </div>
        )}

        {/* 4 Summary KPI Cards */}
        <div className="proxy-kpi-grid">
          <div className="proxy-kpi-card subtle">
            <div className="proxy-kpi-head">
              <span><Activity size={13} /> 原始总流量</span>
            </div>
            <strong className="proxy-kpi-val">{bytes(summary?.rawTotal || 0)}</strong>
            <small>↓ {bytes(summary?.rawDown || 0)} · ↑ {bytes(summary?.rawUp || 0)}</small>
          </div>

          <div className="proxy-kpi-card subtle">
            <div className="proxy-kpi-head">
              <span><Scale size={13} /> 倍率折算消耗</span>
              {(summary?.savedBytes || 0) > 0 && (
                <span className="proxy-saved-pill">省 {bytes(summary!.savedBytes)}</span>
              )}
            </div>
            <strong className="proxy-kpi-val accent">{bytes(summary?.billedTotal || 0)}</strong>
            <small>
              综合倍率 {formatMultiplierLabel(summary?.avgMultiplier || 1)} · ↓ {bytes(summary?.billedDown || 0)} · ↑ {bytes(summary?.billedUp || 0)}
            </small>
          </div>

          <div className="proxy-kpi-card subtle">
            <div className="proxy-kpi-head">
              <span><Layers size={13} /> 活跃订阅 / 节点</span>
            </div>
            <strong className="proxy-kpi-val">
              {summary?.activeProfiles || 0} <small className="proxy-kpi-denom">订阅 · {summary?.activeNodes || 0} 节点</small>
            </strong>
            <small>按节点名称倍率自动折算机场账单</small>
          </div>

          <div className="proxy-kpi-card subtle">
            <div className="proxy-kpi-head">
              <span><Server size={13} /> 主力出口节点</span>
              {summary?.topNodeShare ? <em>{summary.topNodeShare}%</em> : null}
            </div>
            {summary?.topNode ? (
              <>
                <strong className="proxy-kpi-val node-line" title={summary.topNode}>
                  {extractCountryCode(summary.topNode) && (
                    <CountryFlag code={extractCountryCode(summary.topNode)} size="sm" />
                  )}
                  <span>{stripFlagEmoji(summary.topNode)}</span>
                </strong>
                <small>占所选时间段原始流量 {summary.topNodeShare}%</small>
              </>
            ) : (
              <>
                <strong className="proxy-kpi-val muted">暂无记录</strong>
                <small>下载媒体或测速后自动记入</small>
              </>
            )}
          </div>
        </div>

        {/* Dimension Switcher */}
        <div className="proxy-dim-tabs" role="tablist" aria-label="统计维度">
          <button
            type="button"
            role="tab"
            aria-selected={summaryView === "overview"}
            className={summaryView === "overview" ? "active" : ""}
            onClick={() => setSummaryView("overview")}
          >
            <BarChart3 size={13} /> 整体趋势
          </button>
          <button
            type="button"
            role="tab"
            aria-selected={summaryView === "nodes"}
            className={summaryView === "nodes" ? "active" : ""}
            onClick={() => setSummaryView("nodes")}
          >
            <Network size={13} /> 按节点统计
            <small>{summary?.byNode?.length || 0}</small>
          </button>
          <button
            type="button"
            role="tab"
            aria-selected={summaryView === "profiles"}
            className={summaryView === "profiles" ? "active" : ""}
            onClick={() => setSummaryView("profiles")}
          >
            <Layers size={13} /> 按订阅配置（机场）
            <small>{summary?.byProfile?.length || 0}</small>
          </button>
          <button
            type="button"
            role="tab"
            aria-selected={summaryView === "groups"}
            className={summaryView === "groups" ? "active" : ""}
            onClick={() => setSummaryView("groups")}
          >
            <Clock size={13} /> 按代理分组
            <small>{summary?.byGroup?.length || 0}</small>
          </button>
        </div>

        {/* Dimension View Body */}
        {summaryView === "overview" && (
          <div className="proxy-overview-grid">
            <div className="proxy-trend-box">
              <div className="proxy-subpanel-head">
                <strong>原始流量 vs 倍率折算趋势</strong>
                {trendHoverIdx !== null && trend[trendHoverIdx] ? (
                  <div className="proxy-trend-readout" role="status">
                    <b>{trend[trendHoverIdx].label}</b>
                    <span><i className="dot raw" /> 原始 {bytes(trend[trendHoverIdx].raw)}</span>
                    <span><i className="dot dl" /> 折算 <em>{bytes(trend[trendHoverIdx].billed)}</em></span>
                  </div>
                ) : (
                  <div className="proxy-chart-legend">
                    <span><i className="dot raw" /> 原始流量</span>
                    <span><i className="dot dl" /> 折算消耗</span>
                  </div>
                )}
              </div>
              {trend.length === 0 ? (
                <div className="proxy-chart-empty compact">所选时间范围内暂无流量记录</div>
              ) : (
                <div className="proxy-trend-bars">
                  {trend.map((pt, idx) => {
                    const rawH = Math.max(4, Math.round((pt.raw / trendMax) * 100));
                    const billedH = Math.max(3, Math.round((pt.billed / trendMax) * 100));
                    return (
                      <div
                        key={pt.ts}
                        className={`proxy-trend-col ${trendHoverIdx === idx ? "hover" : ""}`}
                        onMouseEnter={() => setTrendHoverIdx(idx)}
                        onMouseLeave={() => setTrendHoverIdx(null)}
                      >
                        <div className="proxy-trend-pair">
                          <span className="bar-raw" style={{ height: `${rawH}%` }} />
                          <span className="bar-billed" style={{ height: `${billedH}%` }} />
                        </div>
                        <small>{pt.label}</small>
                      </div>
                    );
                  })}
                </div>
              )}
            </div>

            <div className="proxy-top-nodes-box">
              <div className="proxy-subpanel-head">
                <strong>节点消耗 Top 5</strong>
                <span>原始 / 折算</span>
              </div>
              {!(summary?.byNode?.length) ? (
                <div className="proxy-chart-empty compact">暂无节点统计</div>
              ) : (
                <div className="proxy-top-list">
                  {summary.byNode.slice(0, 5).map((n) => {
                    const code = extractCountryCode(n.nodeName);
                    return (
                      <div key={`${n.profileName}-${n.nodeName}`} className="proxy-top-row">
                        <div className="proxy-top-row-head">
                          <span className="proxy-top-name" title={n.nodeName}>
                            {code && <CountryFlag code={code} size="xs" />}
                            <span>{stripFlagEmoji(n.nodeName)}</span>
                            <em className={`proxy-mult-badge ${n.multiplier < 1 ? "low" : n.multiplier > 1 ? "high" : "neutral"}`}>
                              {formatMultiplierLabel(n.multiplier)}
                            </em>
                          </span>
                          <span className="proxy-top-vals">
                            {bytes(n.rawTotal)} / <b>{bytes(n.billedTotal)}</b>
                          </span>
                        </div>
                        <div className="proxy-usage-bar">
                          <span style={{ width: `${Math.max(2, n.sharePct)}%` }} />
                        </div>
                      </div>
                    );
                  })}
                </div>
              )}
            </div>
          </div>
        )}

        {summaryView === "nodes" && (
          <div className="proxy-table-wrap">
            {!(summary?.byNode?.length) ? (
              <div className="proxy-chart-empty compact">所选时间范围内暂无节点流量明细</div>
            ) : (
              <table className="proxy-stat-table">
                <thead>
                  <tr>
                    <th>节点名称</th>
                    <th>订阅 / 分组</th>
                    <th className="center">倍率</th>
                    <th className="num">原始下载</th>
                    <th className="num">原始上传</th>
                    <th className="num">原始总计</th>
                    <th className="num">折算消耗</th>
                    <th className="share">占比</th>
                  </tr>
                </thead>
                <tbody>
                  {summary.byNode.map((n) => {
                    const code = extractCountryCode(n.nodeName);
                    return (
                      <tr key={`${n.profileName}-${n.nodeName}`}>
                        <td>
                          <div className="proxy-table-node" title={n.nodeName}>
                            {code && <CountryFlag code={code} size="xs" />}
                            <span>{stripFlagEmoji(n.nodeName)}</span>
                          </div>
                        </td>
                        <td className="muted">
                          {n.profileName} · {stripFlagEmoji(n.groupName)}
                        </td>
                        <td className="center">
                          <span className={`proxy-mult-badge ${n.multiplier < 1 ? "low" : n.multiplier > 1 ? "high" : "neutral"}`}>
                            {formatMultiplierLabel(n.multiplier)}
                          </span>
                        </td>
                        <td className="num">{bytes(n.rawDown)}</td>
                        <td className="num">{bytes(n.rawUp)}</td>
                        <td className="num strong">{bytes(n.rawTotal)}</td>
                        <td className="num billed">{bytes(n.billedTotal)}</td>
                        <td className="share">
                          <div className="proxy-share-cell">
                            <div className="proxy-usage-bar">
                              <span style={{ width: `${Math.max(2, n.sharePct)}%` }} />
                            </div>
                            <span>{n.sharePct}%</span>
                          </div>
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            )}
          </div>
        )}

        {summaryView === "profiles" && (
          <div className="proxy-table-wrap">
            {!(summary?.byProfile?.length) ? (
              <div className="proxy-chart-empty compact">所选时间范围内暂无订阅配置统计</div>
            ) : (
              <table className="proxy-stat-table">
                <thead>
                  <tr>
                    <th>订阅配置（机场）</th>
                    <th className="num">活跃节点</th>
                    <th className="num">原始下载</th>
                    <th className="num">原始上传</th>
                    <th className="num">原始总计</th>
                    <th className="num">折算消耗</th>
                    <th className="share">占比</th>
                  </tr>
                </thead>
                <tbody>
                  {summary.byProfile.map((p) => (
                    <tr key={p.profileName}>
                      <td className="strong">{p.profileName}</td>
                      <td className="num">{p.nodeCount}</td>
                      <td className="num">{bytes(p.rawDown)}</td>
                      <td className="num">{bytes(p.rawUp)}</td>
                      <td className="num strong">{bytes(p.rawTotal)}</td>
                      <td className="num billed">{bytes(p.billedTotal)}</td>
                      <td className="share">
                        <div className="proxy-share-cell">
                          <div className="proxy-usage-bar">
                            <span style={{ width: `${Math.max(2, p.sharePct)}%` }} />
                          </div>
                          <span>{p.sharePct}%</span>
                        </div>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            )}
          </div>
        )}

        {summaryView === "groups" && (
          <div className="proxy-table-wrap">
            {!(summary?.byGroup?.length) ? (
              <div className="proxy-chart-empty compact">所选时间范围内暂无代理分组统计</div>
            ) : (
              <table className="proxy-stat-table">
                <thead>
                  <tr>
                    <th>代理分组</th>
                    <th>所属订阅</th>
                    <th className="num">活跃节点</th>
                    <th className="num">原始下载</th>
                    <th className="num">原始上传</th>
                    <th className="num">原始总计</th>
                    <th className="num">折算消耗</th>
                    <th className="share">占比</th>
                  </tr>
                </thead>
                <tbody>
                  {summary.byGroup.map((g) => (
                    <tr key={`${g.profileName}-${g.groupName}`}>
                      <td>
                        <div className="proxy-table-node">
                          {extractCountryCode(g.groupName) && (
                            <CountryFlag code={extractCountryCode(g.groupName)} size="xs" />
                          )}
                          <span className="strong">{stripFlagEmoji(g.groupName)}</span>
                        </div>
                      </td>
                      <td className="muted">{g.profileName}</td>
                      <td className="num">{g.nodeCount}</td>
                      <td className="num">{bytes(g.rawDown)}</td>
                      <td className="num">{bytes(g.rawUp)}</td>
                      <td className="num strong">{bytes(g.rawTotal)}</td>
                      <td className="num billed">{bytes(g.billedTotal)}</td>
                      <td className="share">
                        <div className="proxy-share-cell">
                          <div className="proxy-usage-bar">
                            <span style={{ width: `${Math.max(2, g.sharePct)}%` }} />
                          </div>
                          <span>{g.sharePct}%</span>
                        </div>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            )}
          </div>
        )}
      </section>
    </div>
  );
}
