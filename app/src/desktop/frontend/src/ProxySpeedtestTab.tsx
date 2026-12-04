import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  Activity,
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
import { pickSteppedRateCeiling } from "./chartUtils";
import { SmoothRateChart } from "./SmoothRateChart";
import {
  CountryFlag,
  extractCountryCode,
  extractMultiplier,
  regionDisplayName,
  stripFlagEmoji,
} from "./proxyMeta";
import type { ProxyEgress, ProxySpeedtestSample, ProxySpeedtestStatus, ProxyStatus, ToastKind } from "./types";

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

function buildPhaseCurve(
  list: ProxySpeedtestSample[],
  pickValue: (s: ProxySpeedtestSample) => number,
  ceilingRef: React.MutableRefObject<number>,
  minCeilingBps: number
) {
  if (list.length < 2) return null;
  let peakVal = 0;
  for (const s of list) {
    const v = pickValue(s);
    if (v > peakVal) peakVal = v;
  }
  const maxY = pickSteppedRateCeiling(peakVal, minCeilingBps, ceilingRef.current > 0 ? ceilingRef.current : undefined);
  ceilingRef.current = maxY;

  const startMs = list[0].elapsedMs;
  const endMs = list[list.length - 1].elapsedMs;
  const spanMs = Math.max(500, endMs - startMs);

  const xCoords = list.map((s, i) => {
    if (endMs > startMs) {
      return Math.max(0, Math.min(100, ((s.elapsedMs - startMs) / spanMs) * 100));
    }
    return (i / (list.length - 1)) * 100;
  });
  const values = list.map(pickValue);
  const xLabels = [
    { pct: 0, text: "0s" },
    { pct: 50, text: `${(spanMs / 2000).toFixed(1)}s` },
    { pct: 100, text: `${(spanMs / 1000).toFixed(1)}s` },
  ];

  return { maxY, startMs, spanMs, xCoords, values, xLabels };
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
  const dlCeilingRef = useRef<number>(0);
  const ulCeilingRef = useRef<number>(0);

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
      dlCeilingRef.current = 0;
      ulCeilingRef.current = 0;
      const next = await call<ProxySpeedtestStatus>("proxySpeedtestStart", {
        maxDownloadMB: dlCap,
        maxUploadMB,
        testUpload,
        threads,
      });
      setSt(next);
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
  const showUpload = testUpload || Boolean(st?.testUpload);

  const dlSamples = useMemo(
    () => samples.filter((s) => s.phase !== "upload"),
    [samples]
  );
  const ulSamples = useMemo(
    () => samples.filter((s) => s.phase === "upload"),
    [samples]
  );

  const dlCurve = useMemo(
    () => buildPhaseCurve(dlSamples, (s) => s.downloadBps, dlCeilingRef, 1024 * 1024),
    [dlSamples]
  );
  const ulCurve = useMemo(
    () => buildPhaseCurve(ulSamples, (s) => s.uploadBps, ulCeilingRef, 512 * 1024),
    [ulSamples]
  );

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
      {/* Control & Target Bar — Structured balanced header */}
      <section className="panel proxy-speed-head">
        <div className="proxy-speed-target">
          <div className="proxy-speed-icon-badge" aria-hidden="true">
            <Gauge size={18} />
          </div>
          <div className="proxy-speed-target-copy">
            <div className="proxy-speed-target-row">
              <strong className="proxy-speed-node" title={activeNode}>
                {nodeCode && <CountryFlag code={nodeCode} size="sm" />}
                <span>{stripFlagEmoji(activeNode) || "未选择节点"}</span>
              </strong>
              {mult.value !== 1 && (
                <span className={`proxy-mult-badge ${mult.value < 1 ? "low" : "high"}`}>{mult.label}</span>
              )}
              <span className="proxy-speed-eyebrow">当前出站测速</span>
            </div>
            <div className="proxy-speed-meta-pills">
              <span className="proxy-speed-meta-pill">
                <small>订阅</small>
                <b>{status.activeProfileName || "—"}</b>
              </span>
              {egress?.ok && (
                <span className="proxy-speed-meta-pill">
                  <small>出口</small>
                  <b className="proxy-real-egress-inline">
                    {egress.countryCode && <CountryFlag code={egress.countryCode} size="xs" />}
                    {regionDisplayName(egress.countryCode || "") || egress.country || "未知"}
                    {egress.city ? ` · ${egress.city}` : ""}
                  </b>
                </span>
              )}
              <span className="proxy-speed-meta-pill">
                <small>通道</small>
                <b>物理网卡 {status.resolvedInterface || "系统"} 直出</b>
              </span>
            </div>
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

      {/* Options Bar — Structured 3-column parameter cells */}
      <section className="panel proxy-speed-config-grid">
        <div className="proxy-speed-cfg-cell">
          <span className="proxy-speed-cfg-title">下载流量上限</span>
          <div className="proxy-speed-cfg-controls">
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
        </div>

        <div className="proxy-speed-cfg-cell">
          <span className="proxy-speed-cfg-title">上传速度测试</span>
          <div className="proxy-speed-cfg-controls">
            <label className="proxy-inline-switch">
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
              <span className="proxy-control-label">{testUpload ? "已开启" : "未开启"}</span>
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
        </div>

        <div className="proxy-speed-cfg-cell proxy-speed-threads-cell">
          <span
            className="proxy-speed-cfg-title proxy-hover-hint"
            data-tip="同时建立的并行连接数。跨境高延迟节点受单连接 TCP 窗口限制，1~2 线程常跑不满带宽；4 线程最贴近 TAK 多线程实际下载速度，8 线程可测节点极限峰值。"
          >
            并发线程数
          </span>
          <div className="proxy-speed-cfg-controls">
            <div className="proxy-speed-threads-select">
              <Select
                ariaLabel="测速并发线程数"
                value={String(threads)}
                disabled={Boolean(st?.running)}
                onChange={(v) => setThreads(Number(v) || 4)}
                options={THREAD_OPTIONS}
              />
            </div>
          </div>
        </div>
      </section>

      {st?.phase === "error" && st.error && (
        <div className="proxy-inline-error" role="alert">
          <span>{st.error}</span>
        </div>
      )}

      {/* 4 Adaptive KPI Cards — Download-only (4 download metrics) vs Split (2 download + 2 upload) */}
      <section className={`proxy-kpi-grid proxy-speed-kpi-grid ${showUpload ? "is-split" : "is-dl-only"}`}>
        {!showUpload ? (
          <>
            <div className="panel proxy-kpi-card speed-kpi">
              <div className="proxy-kpi-head">
                <span><Activity size={13} /> 实时下载速度</span>
                {st?.running && st.phase === "download" && <Loader2 size={13} className="spin" />}
              </div>
              <div className="proxy-kpi-main">
                <strong className="proxy-kpi-val">{fmtBps(st?.currentDownloadBps || 0)}</strong>
              </div>
              <div className="proxy-kpi-meta">
                <span>{fmtMbps(st?.currentDownloadBps || 0)}</span>
                <span className="proxy-kpi-tag">{st?.running ? "采集中" : st?.samples?.length ? "已结束" : "待测速"}</span>
              </div>
            </div>

            <div className="panel proxy-kpi-card speed-kpi is-primary">
              <div className="proxy-kpi-head">
                <span><ArrowDownToLine size={13} /> 平均下载速度</span>
              </div>
              <div className="proxy-kpi-main">
                <strong className="proxy-kpi-val accent">{fmtBps(st?.avgDownloadBps || 0)}</strong>
              </div>
              <div className="proxy-kpi-meta">
                <span>{fmtMbps(st?.avgDownloadBps || 0)}</span>
                {dlCurve && <span className="proxy-kpi-tag">耗时 {(dlCurve.spanMs / 1000).toFixed(1)}s</span>}
              </div>
            </div>

            <div className="panel proxy-kpi-card speed-kpi">
              <div className="proxy-kpi-head">
                <span><Zap size={13} /> 峰值下载速度</span>
              </div>
              <div className="proxy-kpi-main">
                <strong className="proxy-kpi-val">{fmtBps(st?.peakDownloadBps || 0)}</strong>
              </div>
              <div className="proxy-kpi-meta">
                <span>{fmtMbps(st?.peakDownloadBps || 0)}</span>
                <span className="proxy-kpi-tag">{threads} 线程并发</span>
              </div>
            </div>

            <div className="panel proxy-kpi-card speed-kpi">
              <div className="proxy-kpi-head">
                <span><Globe size={13} /> 下载流量进度</span>
                <em>{dlProgress}%</em>
              </div>
              <div className="proxy-kpi-main">
                <strong className="proxy-kpi-val">
                  {bytes(st?.downloadedBytes || 0)}
                  <small className="proxy-kpi-denom"> / {st?.maxDownloadMB || maxDownloadMB} MB</small>
                </strong>
              </div>
              <div className="proxy-kpi-bar-wrap">
                <div className="proxy-usage-bar">
                  <span style={{ width: `${dlProgress}%` }} />
                </div>
              </div>
            </div>
          </>
        ) : (
          <>
            {/* Left 2: Download Speed + Download Progress */}
            <div className="panel proxy-kpi-card speed-kpi is-primary">
              <div className="proxy-kpi-head">
                <span><ArrowDownToLine size={13} /> 下载速度（平均）</span>
                {st?.running && st.phase === "download" && <Loader2 size={13} className="spin" />}
              </div>
              <div className="proxy-kpi-main">
                <strong className="proxy-kpi-val accent">{fmtBps(st?.avgDownloadBps || 0)}</strong>
                <span className="proxy-kpi-mbps">{fmtMbps(st?.avgDownloadBps || 0)}</span>
              </div>
              <div className="proxy-kpi-meta">
                <span>峰值 <b>{fmtBps(st?.peakDownloadBps || 0)}</b></span>
                {st?.running && st.phase === "download" && (
                  <span className="proxy-kpi-live dl">实时 {fmtBps(st?.currentDownloadBps || 0)}</span>
                )}
              </div>
            </div>

            <div className="panel proxy-kpi-card speed-kpi">
              <div className="proxy-kpi-head">
                <span><Globe size={13} /> 下载流量进度</span>
                <em>{dlProgress}%</em>
              </div>
              <div className="proxy-kpi-main">
                <strong className="proxy-kpi-val">
                  {bytes(st?.downloadedBytes || 0)}
                  <small className="proxy-kpi-denom"> / {st?.maxDownloadMB || maxDownloadMB} MB</small>
                </strong>
              </div>
              <div className="proxy-kpi-bar-wrap">
                <div className="proxy-usage-bar">
                  <span style={{ width: `${dlProgress}%` }} />
                </div>
              </div>
            </div>

            {/* Right 2: Upload Speed + Upload Progress */}
            <div className="panel proxy-kpi-card speed-kpi is-upload">
              <div className="proxy-kpi-head">
                <span><ArrowUpFromLine size={13} /> 上传速度（平均）</span>
                {st?.running && st.phase === "upload" && <Loader2 size={13} className="spin" />}
              </div>
              <div className="proxy-kpi-main">
                <strong className="proxy-kpi-val ok">{fmtBps(st?.avgUploadBps || 0)}</strong>
                <span className="proxy-kpi-mbps">{fmtMbps(st?.avgUploadBps || 0)}</span>
              </div>
              <div className="proxy-kpi-meta">
                <span>峰值 <b>{fmtBps(st?.peakUploadBps || 0)}</b></span>
                {st?.running && st.phase === "upload" && (
                  <span className="proxy-kpi-live ul">实时 {fmtBps(st?.currentUploadBps || 0)}</span>
                )}
              </div>
            </div>

            <div className="panel proxy-kpi-card speed-kpi">
              <div className="proxy-kpi-head">
                <span><ArrowUpFromLine size={13} /> 上传流量进度</span>
                <em className="ok">{ulProgress}%</em>
              </div>
              <div className="proxy-kpi-main">
                <strong className="proxy-kpi-val">
                  {bytes(st?.uploadedBytes || 0)}
                  <small className="proxy-kpi-denom"> / {st?.maxUploadMB || maxUploadMB} MB</small>
                </strong>
              </div>
              <div className="proxy-kpi-bar-wrap">
                <div className="proxy-usage-bar ok">
                  <span style={{ width: `${ulProgress}%` }} />
                </div>
              </div>
            </div>
          </>
        )}
      </section>

      {/* Independent Download & Upload Speed Curves (side-by-side when upload enabled) */}
      <section className={`proxy-speed-charts-grid ${showUpload ? "is-split" : ""}`}>
        {/* Download Chart */}
        <div className="panel proxy-chart-card">
          <div className="proxy-chart-head">
            <div>
              <h3>下载速度曲线</h3>
              <span className="proxy-chart-sub">
                {dlCurve
                  ? `已采样 ${dlSamples.length} 点 · 耗时 ${(dlCurve.spanMs / 1000).toFixed(1)}s`
                  : "点击右上角「开始测速」采集下载速率曲线"}
              </span>
            </div>
            <div className="proxy-chart-legend">
              <span><i className="dot dl" /> 下载速率</span>
              {st?.peakDownloadBps ? (
                <span className="proxy-chart-peak">峰值 {fmtBps(st.peakDownloadBps)}</span>
              ) : null}
            </div>
          </div>

          <div className="proxy-chart-stage">
            {!dlCurve ? (
              <div className="proxy-chart-empty">
                {st?.running && st.phase === "download" ? (
                  <>
                    <Loader2 size={18} className="spin" />
                    <span>正在建立下载连接并采集曲线…</span>
                  </>
                ) : (
                  <span>暂无下载测速数据</span>
                )}
              </div>
            ) : (
              <SmoothRateChart
                xCoords={dlCurve.xCoords}
                series={[
                  {
                    id: "dl",
                    color: "var(--accent)",
                    values: dlCurve.values,
                    strokeWidth: 2.2,
                    fillOpacity: 0.26,
                  },
                ]}
                maxY={dlCurve.maxY}
                formatY={fmtBps}
                xLabels={dlCurve.xLabels}
                height={208}
                ariaLabel="下载速度曲线"
                renderTooltip={(idx) => {
                  const s = dlSamples[idx];
                  if (!s) return null;
                  const relSec = Math.max(0, (s.elapsedMs - dlCurve.startMs) / 1000);
                  return (
                    <>
                      <div className="proxy-tt-head">
                        <strong>{relSec.toFixed(2)}s</strong>
                        <span>下载阶段</span>
                      </div>
                      <div className="proxy-tt-row">
                        <span><i className="dot dl" /> 实时下载</span>
                        <b>{fmtBps(s.downloadBps)}</b>
                      </div>
                      <div className="proxy-tt-row">
                        <span>换算带宽</span>
                        <b>{fmtMbps(s.downloadBps)}</b>
                      </div>
                      <div className="proxy-tt-foot">累计下载 {bytes(s.downloadedBytes)}</div>
                    </>
                  );
                }}
              />
            )}
          </div>
        </div>

        {/* Upload Chart (independent right-hand panel when upload test is enabled) */}
        {showUpload && (
          <div className="panel proxy-chart-card">
            <div className="proxy-chart-head">
              <div>
                <h3>上传速度曲线</h3>
                <span className="proxy-chart-sub">
                  {ulCurve
                    ? `已采样 ${ulSamples.length} 点 · 耗时 ${(ulCurve.spanMs / 1000).toFixed(1)}s`
                    : st?.running && st.phase === "download"
                    ? "下载阶段完成后自动开始上行测速"
                    : "独立纵轴展示上行速率变化"}
                </span>
              </div>
              <div className="proxy-chart-legend">
                <span><i className="dot ul" /> 上传速率</span>
                {st?.peakUploadBps ? (
                  <span className="proxy-chart-peak">峰值 {fmtBps(st.peakUploadBps)}</span>
                ) : null}
              </div>
            </div>

            <div className="proxy-chart-stage">
              {!ulCurve ? (
                <div className="proxy-chart-empty">
                  {st?.running ? (
                    <>
                      <Loader2 size={18} className="spin" />
                      <span>
                        {st.phase === "upload"
                          ? "正在建立上传连接并采集曲线…"
                          : "等待下载测速完成后开始上传测试…"}
                      </span>
                    </>
                  ) : (
                    <span>暂无上传测速数据</span>
                  )}
                </div>
              ) : (
                <SmoothRateChart
                  xCoords={ulCurve.xCoords}
                  series={[
                    {
                      id: "ul",
                      color: "var(--ok)",
                      values: ulCurve.values,
                      strokeWidth: 2.2,
                      fillOpacity: 0.24,
                    },
                  ]}
                  maxY={ulCurve.maxY}
                  formatY={fmtBps}
                  xLabels={ulCurve.xLabels}
                  height={208}
                  ariaLabel="上传速度曲线"
                  renderTooltip={(idx) => {
                    const s = ulSamples[idx];
                    if (!s) return null;
                    const relSec = Math.max(0, (s.elapsedMs - ulCurve.startMs) / 1000);
                    return (
                      <>
                        <div className="proxy-tt-head">
                          <strong>{relSec.toFixed(2)}s</strong>
                          <span>上传阶段</span>
                        </div>
                        <div className="proxy-tt-row">
                          <span><i className="dot ul" /> 实时上传</span>
                          <b>{fmtBps(s.uploadBps)}</b>
                        </div>
                        <div className="proxy-tt-row">
                          <span>换算带宽</span>
                          <b>{fmtMbps(s.uploadBps)}</b>
                        </div>
                        <div className="proxy-tt-foot">累计上传 {bytes(s.uploadedBytes)}</div>
                      </>
                    );
                  }}
                />
              )}
            </div>
          </div>
        )}
      </section>
    </div>
  );
}
