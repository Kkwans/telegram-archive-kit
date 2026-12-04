import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  ArrowDownToLine,
  ArrowUpFromLine,
  Gauge,
  Globe,
  Loader2,
  Play,
  Square,
  Zap,
} from "lucide-react";
import { call } from "./rpc";
import { bytes } from "./format";
import { Select } from "./Select";
import { buildSmoothAreaPath, buildSmoothLinePath, pickSteppedRateCeiling } from "./chartUtils";
import {
  CountryFlag,
  extractCountryCode,
  extractMultiplier,
  regionDisplayName,
  stripFlagEmoji,
} from "./proxyMeta";
import type { ProxyEgress, ProxySpeedtestStatus, ProxyStatus, ToastKind } from "./types";

const DOWNLOAD_CAP_PRESETS = [50, 100, 200, 500];
const THREAD_OPTIONS = [
  { value: "1", label: "1 线程" },
  { value: "2", label: "2 线程" },
  { value: "4", label: "4 线程（推荐）" },
  { value: "8", label: "8 线程" },
];

function fmtBps(bps: number): string {
  if (!Number.isFinite(bps) || bps <= 0) return "0 KB/s";
  if (bps < 1024 * 1024) return `${(bps / 1024).toFixed(bps < 102400 ? 1 : 0)} KB/s`;
  const mb = bps / (1024 * 1024);
  return `${Number.isInteger(mb) || mb >= 100 ? mb.toFixed(0) : mb >= 10 ? mb.toFixed(1) : mb.toFixed(2)} MB/s`;
}

function fmtMbps(bps: number): string {
  if (!Number.isFinite(bps) || bps <= 0) return "0 Mbps";
  return `${((bps * 8) / 1_000_000).toFixed(1)} Mbps`;
}

export function ProxySpeedtestTab({
  status,
  egress,
  toast,
}: {
  status: ProxyStatus;
  egress: ProxyEgress | null;
  toast: (text: string, kind?: ToastKind | boolean) => void;
}) {
  const [maxDownloadMB, setMaxDownloadMB] = useState(200);
  const [customCap, setCustomCap] = useState("200");
  const [testUpload, setTestUpload] = useState(false);
  const [maxUploadMB, setMaxUploadMB] = useState(30);
  const [threads, setThreads] = useState(4);
  const [st, setSt] = useState<ProxySpeedtestStatus | null>(null);
  const [hoverIdx, setHoverIdx] = useState<number | null>(null);
  const svgRef = useRef<SVGSVGElement | null>(null);
  const yCeilingRef = useRef<number>(4 * 1024 * 1024);

  const poll = useCallback(async () => {
    try {
      const next = await call<ProxySpeedtestStatus>("proxySpeedtestStatus");
      setSt(next);
    } catch {
      // ignore transient poll error
    }
  }, []);

  useEffect(() => {
    void poll();
  }, [poll]);

  useEffect(() => {
    if (!st?.running) return;
    const timer = window.setInterval(() => {
      void poll();
    }, 250);
    return () => window.clearInterval(timer);
  }, [st?.running, poll]);

  const start = async () => {
    const dlCap = Math.max(10, Math.min(2048, Number(customCap) || maxDownloadMB || 200));
    setMaxDownloadMB(dlCap);
    setCustomCap(String(dlCap));
    try {
      yCeilingRef.current = 4 * 1024 * 1024;
      const next = await call<ProxySpeedtestStatus>("proxySpeedtestStart", {
        maxDownloadMB: dlCap,
        maxUploadMB,
        testUpload,
        threads,
      });
      setSt(next);
      setHoverIdx(null);
    } catch (e) {
      toast((e as Error).message, "error");
    }
  };

  const stop = async () => {
    try {
      const next = await call<ProxySpeedtestStatus>("proxySpeedtestStop");
      setSt(next);
      toast("已停止当前节点测速", "info");
    } catch (e) {
      toast((e as Error).message, "error");
    }
  };

  const activeNode = status.effectiveNode || status.activeNode || "";
  const nodeCode = extractCountryCode(activeNode);
  const mult = extractMultiplier(activeNode);
  const samples = st?.samples || [];

  const chart = useMemo(() => {
    const W = 760;
    const H = 230;
    const padL = 62;
    const padR = 16;
    const padT = 18;
    const padB = 28;
    const innerW = W - padL - padR;
    const innerH = H - padT - padB;
    const baseY = padT + innerH;

    let peakVal = 0;
    for (const s of samples) {
      if (s.downloadBps > peakVal) peakVal = s.downloadBps;
      if (s.uploadBps > peakVal) peakVal = s.uploadBps;
    }
    const maxVal = pickSteppedRateCeiling(peakVal, 1024 * 1024, samples.length > 0 ? yCeilingRef.current : undefined);
    yCeilingRef.current = maxVal;

    const maxElapsed = Math.max(1000, samples.length ? samples[samples.length - 1].elapsedMs : 1000);
    const xOf = (ms: number) => padL + (ms / maxElapsed) * innerW;
    const yOf = (bps: number) => baseY - Math.min(1, Math.max(0, bps / maxVal)) * innerH;

    const dlPts = samples.map((s) => ({ x: xOf(s.elapsedMs), y: yOf(s.downloadBps) }));
    const ulPts = samples.map((s) => ({ x: xOf(s.elapsedMs), y: yOf(s.uploadBps) }));

    const dlLine = buildSmoothLinePath(dlPts, padT, baseY);
    const dlArea = buildSmoothAreaPath(dlPts, baseY, padT, baseY);
    const ulLine = buildSmoothLinePath(ulPts, padT, baseY);
    const ulArea = buildSmoothAreaPath(ulPts, baseY, padT, baseY);

    const yTicks = [0, 0.25, 0.5, 0.75, 1].map((r) => ({
      y: padT + innerH * (1 - r),
      label: fmtBps(maxVal * r),
    }));

    return { W, H, padL, padR, padT, padB, innerW, innerH, maxVal, maxElapsed, xOf, yOf, dlLine, dlArea, ulLine, ulArea, yTicks };
  }, [samples]);

  const onChartMove = (e: React.MouseEvent<SVGSVGElement>) => {
    if (!samples.length || !svgRef.current) return;
    const rect = svgRef.current.getBoundingClientRect();
    const relX = ((e.clientX - rect.left) / rect.width) * chart.W;
    const ratio = Math.max(0, Math.min(1, (relX - chart.padL) / chart.innerW));
    const targetMs = ratio * chart.maxElapsed;
    let best = 0;
    let bestDiff = Infinity;
    for (let i = 0; i < samples.length; i++) {
      const diff = Math.abs(samples[i].elapsedMs - targetMs);
      if (diff < bestDiff) {
        bestDiff = diff;
        best = i;
      }
    }
    setHoverIdx(best);
  };

  const hovered = hoverIdx !== null && samples[hoverIdx] ? samples[hoverIdx] : null;
  const dlProgress =
    st && st.targetDownloadBytes > 0
      ? Math.min(100, Math.round((st.downloadedBytes * 100) / st.targetDownloadBytes))
      : 0;
  const ulProgress =
    st && st.targetUploadBytes > 0
      ? Math.min(100, Math.round((st.uploadedBytes * 100) / st.targetUploadBytes))
      : 0;

  if (!status.running) {
    return (
      <div className="panel state-box proxy-empty">
        <Gauge size={28} />
        <h3>独立代理尚未启动</h3>
        <p>请先开启上方独立代理开关并选择一个节点，即可在此测量当前节点的真实下载与上传速度曲线。</p>
      </div>
    );
  }

  return (
    <div className="proxy-speed-wrap">
      {/* Control & Target Bar */}
      <section className="panel proxy-speed-head">
        <div className="proxy-speed-target">
          <div className="proxy-speed-target-row">
            <span className="proxy-speed-eyebrow">当前测速节点</span>
            <strong className="proxy-speed-node">
              {nodeCode && <CountryFlag code={nodeCode} size="sm" />}
              <span>{stripFlagEmoji(activeNode) || "未选择节点"}</span>
              {mult.value !== 1 && (
                <span className={`proxy-mult-badge ${mult.value < 1 ? "low" : "high"}`}>{mult.label}</span>
              )}
            </strong>
          </div>
          <div className="proxy-speed-sub">
            <span>订阅：{status.activeProfileName || "—"}</span>
            {egress?.ok && (
              <>
                <span className="proxy-sep">·</span>
                <span className="proxy-real-egress-inline">
                  真实出口：
                  {egress.countryCode && <CountryFlag code={egress.countryCode} size="xs" />}
                  {regionDisplayName(egress.countryCode || "") || egress.country || "未知"}
                  {egress.city ? ` · ${egress.city}` : ""}
                </span>
              </>
            )}
            <span className="proxy-sep">·</span>
            <span>仅测试当前出站节点（经物理网卡 {status.resolvedInterface || "系统"} 直出）</span>
          </div>
        </div>

        <div className="proxy-speed-cta">
          {st?.running ? (
            <button type="button" className="btn danger" onClick={() => void stop()}>
              <Square size={13} /> 停止测速
            </button>
          ) : (
            <button type="button" className="btn primary" onClick={() => void start()} disabled={!activeNode}>
              <Play size={13} /> 开始测速
            </button>
          )}
        </div>
      </section>

      {/* Options Strip — Clean 3-group symmetric toolbar */}
      <section className="panel proxy-speed-config">
        <div className="proxy-speed-cfg-item">
          <span className="proxy-control-label">下载上限</span>
          <div className="proxy-seg">
            {DOWNLOAD_CAP_PRESETS.map((mb) => (
              <button
                key={mb}
                type="button"
                className={maxDownloadMB === mb ? "on" : ""}
                disabled={Boolean(st?.running)}
                onClick={() => {
                  setMaxDownloadMB(mb);
                  setCustomCap(String(mb));
                }}
              >
                {mb} MB
              </button>
            ))}
          </div>
          <div className="proxy-speed-custom-mb">
            <input
              type="number"
              min={10}
              max={2048}
              step={10}
              disabled={Boolean(st?.running)}
              value={customCap}
              onChange={(e) => {
                setCustomCap(e.target.value);
                const n = Number(e.target.value);
                if (Number.isFinite(n) && n >= 10) setMaxDownloadMB(n);
              }}
              aria-label="自定义最大下载流量 MB"
            />
            <span>MB</span>
          </div>
        </div>

        <span className="proxy-speed-sep" aria-hidden="true" />

        <div className="proxy-speed-cfg-item">
          <label className="proxy-inline-switch">
            <span className="proxy-control-label">测试上传</span>
            <span className={`switch ${testUpload ? "on" : ""}`}>
              <input
                type="checkbox"
                role="switch"
                checked={testUpload}
                disabled={Boolean(st?.running)}
                onChange={(e) => setTestUpload(e.target.checked)}
                aria-label="同时测试上传速度"
              />
              <i />
            </span>
          </label>
          <div className={`proxy-speed-custom-mb ${!testUpload ? "is-disabled" : ""}`}>
            <input
              type="number"
              min={5}
              max={512}
              step={5}
              disabled={Boolean(st?.running) || !testUpload}
              value={maxUploadMB}
              onChange={(e) => setMaxUploadMB(Math.max(5, Math.min(512, Number(e.target.value) || 30)))}
              aria-label="上传流量上限 MB"
            />
            <span>MB</span>
          </div>
        </div>

        <span className="proxy-speed-sep" aria-hidden="true" />

        <div className="proxy-speed-cfg-item proxy-speed-threads">
          <span
            className="proxy-control-label proxy-hover-hint"
            data-tip="同时建立的并行连接数。跨境高延迟节点受单连接 TCP 窗口限制，1~2 线程常跑不满带宽；4 线程最贴近 TAK 多线程实际下载速度，8 线程可测节点极限峰值。"
          >
            并发线程
          </span>
          <Select
            ariaLabel="测速并发线程数"
            value={String(threads)}
            disabled={Boolean(st?.running)}
            onChange={(v) => setThreads(Number(v) || 4)}
            options={THREAD_OPTIONS}
          />
        </div>
      </section>

      {st?.phase === "error" && st.error && (
        <div className="proxy-inline-error" role="alert">
          <span>{st.error}</span>
        </div>
      )}

      {/* 4 KPI Cards */}
      <section className="proxy-kpi-grid">
        <div className="panel proxy-kpi-card">
          <div className="proxy-kpi-head">
            <span><ArrowDownToLine size={13} /> 平均下载速度</span>
            {st?.running && st.phase === "download" && <Loader2 size={13} className="spin" />}
          </div>
          <strong className="proxy-kpi-val accent">{fmtBps(st?.avgDownloadBps || 0)}</strong>
          <small>{fmtMbps(st?.avgDownloadBps || 0)} · 实时 {fmtBps(st?.currentDownloadBps || 0)}</small>
        </div>

        <div className="panel proxy-kpi-card">
          <div className="proxy-kpi-head">
            <span><Zap size={13} /> 峰值下载速度</span>
          </div>
          <strong className="proxy-kpi-val">{fmtBps(st?.peakDownloadBps || 0)}</strong>
          <small>{fmtMbps(st?.peakDownloadBps || 0)}</small>
        </div>

        <div className="panel proxy-kpi-card">
          <div className="proxy-kpi-head">
            <span><Globe size={13} /> 已测流量进度</span>
            <em>{st?.phase === "upload" ? `${ulProgress}%` : `${dlProgress}%`}</em>
          </div>
          <strong className="proxy-kpi-val">
            {bytes(st?.downloadedBytes || 0)}
            <small className="proxy-kpi-denom"> / {st?.maxDownloadMB || maxDownloadMB} MB</small>
          </strong>
          <div className="proxy-usage-bar">
            <span style={{ width: `${dlProgress}%` }} />
          </div>
        </div>

        <div className="panel proxy-kpi-card">
          <div className="proxy-kpi-head">
            <span><ArrowUpFromLine size={13} /> 上传速度</span>
            {st?.running && st.phase === "upload" && <Loader2 size={13} className="spin" />}
          </div>
          {st?.testUpload || testUpload ? (
            <>
              <strong className="proxy-kpi-val ok">{fmtBps(st?.avgUploadBps || 0)}</strong>
              <small>峰值 {fmtBps(st?.peakUploadBps || 0)} · {bytes(st?.uploadedBytes || 0)}</small>
            </>
          ) : (
            <>
              <strong className="proxy-kpi-val muted">未开启</strong>
              <small>勾选上方「同时测试上传」可测上行带宽</small>
            </>
          )}
        </div>
      </section>

      {/* Interactive Speed Curve */}
      <section className="panel proxy-chart-card">
        <div className="proxy-chart-head">
          <div>
            <h3>实时测速曲线</h3>
            <span className="proxy-chart-sub">
              {samples.length
                ? `已采样 ${samples.length} 个点 · 耗时 ${((st?.elapsedMs || 0) / 1000).toFixed(1)}s（移动鼠标查看曲线明细）`
                : "点击右上角「开始测速」开始采集当前节点的下载 / 上传速率曲线"}
            </span>
          </div>
          <div className="proxy-chart-legend">
            <span><i className="dot dl" /> 下载速率</span>
            {(testUpload || st?.testUpload) && <span><i className="dot ul" /> 上传速率</span>}
          </div>
        </div>

        <div className="proxy-chart-stage">
          {samples.length < 2 ? (
            <div className="proxy-chart-empty">
              {st?.running ? (
                <>
                  <Loader2 size={18} className="spin" />
                  <span>正在建立连接并采集速率曲线…</span>
                </>
              ) : (
                <span>暂无测速数据</span>
              )}
            </div>
          ) : (
            <>
              <svg
                ref={svgRef}
                className="proxy-svg-chart"
                viewBox={`0 0 ${chart.W} ${chart.H}`}
                preserveAspectRatio="none"
                onMouseMove={onChartMove}
                onMouseLeave={() => setHoverIdx(null)}
              >
                <defs>
                  <linearGradient id="speedDlGrad" x1="0" y1="0" x2="0" y2="1">
                    <stop offset="0%" stopColor="var(--accent)" stopOpacity="0.28" />
                    <stop offset="100%" stopColor="var(--accent)" stopOpacity="0.01" />
                  </linearGradient>
                  <linearGradient id="speedUlGrad" x1="0" y1="0" x2="0" y2="1">
                    <stop offset="0%" stopColor="var(--ok)" stopOpacity="0.24" />
                    <stop offset="100%" stopColor="var(--ok)" stopOpacity="0.01" />
                  </linearGradient>
                </defs>
                {chart.yTicks.map((t, i) => (
                  <g key={i}>
                    <line
                      x1={chart.padL}
                      x2={chart.W - chart.padR}
                      y1={t.y}
                      y2={t.y}
                      className="proxy-chart-grid"
                    />
                    <text x={chart.padL - 8} y={t.y + 3.5} textAnchor="end" className="proxy-chart-axis">
                      {t.label}
                    </text>
                  </g>
                ))}
                {chart.dlArea && <path d={chart.dlArea} fill="url(#speedDlGrad)" />}
                {chart.dlLine && <path d={chart.dlLine} fill="none" stroke="var(--accent)" strokeWidth="2.2" />}
                {(testUpload || st?.testUpload) && chart.ulArea && <path d={chart.ulArea} fill="url(#speedUlGrad)" />}
                {(testUpload || st?.testUpload) && chart.ulLine && (
                  <path d={chart.ulLine} fill="none" stroke="var(--ok)" strokeWidth="2" />
                )}
                {hovered && (
                  <g>
                    <line
                      x1={chart.xOf(hovered.elapsedMs)}
                      x2={chart.xOf(hovered.elapsedMs)}
                      y1={chart.padT}
                      y2={chart.H - chart.padB}
                      className="proxy-chart-cursor"
                    />
                    <circle
                      cx={chart.xOf(hovered.elapsedMs)}
                      cy={chart.yOf(hovered.downloadBps)}
                      r="4.2"
                      fill="var(--accent)"
                      stroke="var(--surface)"
                      strokeWidth="2"
                    />
                    {(testUpload || st?.testUpload) && hovered.uploadBps > 0 && (
                      <circle
                        cx={chart.xOf(hovered.elapsedMs)}
                        cy={chart.yOf(hovered.uploadBps)}
                        r="4.2"
                        fill="var(--ok)"
                        stroke="var(--surface)"
                        strokeWidth="2"
                      />
                    )}
                  </g>
                )}
                <text x={chart.padL} y={chart.H - 6} className="proxy-chart-axis">0s</text>
                <text x={chart.padL + chart.innerW / 2} y={chart.H - 6} textAnchor="middle" className="proxy-chart-axis">
                  {((chart.maxElapsed / 2) / 1000).toFixed(1)}s
                </text>
                <text x={chart.W - chart.padR} y={chart.H - 6} textAnchor="end" className="proxy-chart-axis">
                  {(chart.maxElapsed / 1000).toFixed(1)}s
                </text>
              </svg>

              {hovered && (
                <div
                  className="proxy-chart-tooltip"
                  style={{
                    left: `${Math.min(72, Math.max(8, (chart.xOf(hovered.elapsedMs) / chart.W) * 100))}%`,
                  }}
                >
                  <div className="proxy-tt-head">
                    <strong>{(hovered.elapsedMs / 1000).toFixed(2)}s</strong>
                    <span>{hovered.phase === "upload" ? "上传阶段" : "下载阶段"}</span>
                  </div>
                  <div className="proxy-tt-row">
                    <span><i className="dot dl" /> 下载</span>
                    <b>{fmtBps(hovered.downloadBps)} ({fmtMbps(hovered.downloadBps)})</b>
                  </div>
                  {(testUpload || st?.testUpload) && (
                    <div className="proxy-tt-row">
                      <span><i className="dot ul" /> 上传</span>
                      <b>{fmtBps(hovered.uploadBps)} ({fmtMbps(hovered.uploadBps)})</b>
                    </div>
                  )}
                  <div className="proxy-tt-foot">
                    累计下载 {bytes(hovered.downloadedBytes)}
                    {hovered.uploadedBytes > 0 ? ` · 上传 ${bytes(hovered.uploadedBytes)}` : ""}
                  </div>
                </div>
              )}
            </>
          )}
        </div>
      </section>
    </div>
  );
}
