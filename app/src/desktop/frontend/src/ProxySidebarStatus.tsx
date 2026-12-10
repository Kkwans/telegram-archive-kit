import { useEffect, useRef, useState } from "react";
import { ArrowDown, ArrowUp, Copy, Loader2, Network, Power } from "lucide-react";
import { openContextMenu, type ContextMenuItem } from "./ContextMenu";
import { CountryFlag, extractCountryCode, regionDisplayName, stripFlagEmoji } from "./proxyMeta";
import { call } from "./rpc";
import type { ProxySummary } from "./types";

export type ProxySidebarTab = "nodes" | "monitor";

function fmtSideRate(bps?: number): string {
  if (!bps || !Number.isFinite(bps) || bps <= 0) return "0 B/s";
  if (bps < 1024) return `${Math.round(bps)} B/s`;
  if (bps < 1024 * 1024) return `${(bps / 1024).toFixed(bps < 10240 ? 1 : 0)} KB/s`;
  return `${(bps / (1024 * 1024)).toFixed(1)} MB/s`;
}

function proxyStrategyText(mode?: string): string {
  switch (mode) {
    case "fallback": return "故障转移";
    case "url-test": return "自动最优";
    case "load-balance": return "负载均衡";
    default: return "指定节点";
  }
}

function proxyTooltip(summary: ProxySummary | null, collapsed: boolean): { heading?: string; body: string } {
  if (!summary?.running) return { heading: "独立代理未开启", body: "点击配置订阅链接与节点" };
  const effNode = stripFlagEmoji(summary.effectiveNode || summary.nodeName || "") || "已启用";
  const realArea = [
    summary.realCountryCode ? regionDisplayName(summary.realCountryCode) : summary.realCountry,
    summary.realCity,
  ].filter(Boolean).join(" · ");
  const lines: string[] = [];
  if (summary.profileName) lines.push(`订阅配置：${summary.profileName}`);
  if (realArea) lines.push(`真实出口：${realArea}`);
  lines.push(`出站策略：${proxyStrategyText(summary.strategyMode)}`);
  if (summary.delay && summary.delay > 0) lines.push(`节点延迟：${summary.delay} ms`);
  if (summary.mixedPort) lines.push(`本地端口：127.0.0.1:${summary.mixedPort}`);
  if (collapsed) lines.push(`实时速率：↓ ${fmtSideRate(summary.downBps)} · ↑ ${fmtSideRate(summary.upBps)}`);
  lines.push("点击打开节点选择");
  return { heading: collapsed ? effNode : "独立代理运行中", body: lines.join("\n") };
}

export function ProxySidebarStatus({
  summary, collapsed, onOpenTab, onDelayMeasured, onRefresh, toast,
}: {
  summary: ProxySummary | null;
  collapsed: boolean;
  onOpenTab: (tab: ProxySidebarTab) => void;
  onDelayMeasured: (node: string, delay: number) => void;
  onRefresh: () => void;
  toast: (text: string, error?: boolean) => void;
}) {
  const [testingNode, setTestingNode] = useState("");
  const request = useRef<{ node: string; controller: AbortController } | null>(null);
  const current = useRef(summary);
  current.current = summary;
  const node = summary?.effectiveNode || summary?.nodeName || "";
  const running = !!summary?.running;
  const nodeLabel = stripFlagEmoji(node) || node;
  const code = extractCountryCode(node);
  const tip = proxyTooltip(summary, collapsed);
  const testing = testingNode === node && !!node;
  const delay = summary?.delay ?? 0;
  const tone = delay < 0 ? "bad" : delay === 0 ? "idle" : delay < 220 ? "ok" : delay < 520 ? "warn" : "bad";
  const delayText = delay > 0 ? `${delay} ms` : delay < 0 ? "超时" : "—";

  useEffect(() => {
    if (request.current && (!running || request.current.node !== node)) {
      request.current.controller.abort();
      request.current = null;
      setTestingNode("");
    }
  }, [node, running]);

  useEffect(() => () => request.current?.controller.abort(), []);

  const measureDelay = async () => {
    if (!running || !node || request.current) return;
    const active = { node, controller: new AbortController() };
    request.current = active;
    setTestingNode(node);
    try {
      const result = await call<{ node: string; delay: number }>("proxyTestDelay", { node }, active.controller.signal);
      if (request.current === active && result.node === node && current.current?.running &&
          (current.current.effectiveNode || current.current.nodeName) === node) {
        onDelayMeasured(node, result.delay);
      }
    } catch (error) {
      if (!active.controller.signal.aborted && request.current === active) {
        onDelayMeasured(node, -1);
        toast((error as Error).message, true);
      }
    } finally {
      if (request.current === active) {
        request.current = null;
        setTestingNode("");
      }
    }
  };

  return (
    <div
      className={`side-proxy-pill ${running ? "on" : ""}`}
      onClick={() => onOpenTab("nodes")}
      onContextMenu={(event) => {
        const items: ContextMenuItem[] = [
          { label: "打开网络代理", icon: <Network size={14} />, onSelect: () => onOpenTab("nodes") },
          {
            label: running ? "关闭独立代理" : "开启独立代理",
            icon: <Power size={14} />,
            onSelect: () => {
              call("proxySetEnabled", { enabled: !running })
                .then(() => { toast(running ? "已关闭独立代理" : "已开启独立代理"); onRefresh(); })
                .catch((error: Error) => toast(error.message, true));
            },
          },
        ];
        if (running && nodeLabel) {
          items.push({ type: "divider" });
          items.push({
            label: "复制当前节点名称",
            icon: <Copy size={14} />,
            onSelect: () => {
              navigator.clipboard?.writeText(nodeLabel).then(() => toast("已复制节点名称")).catch(() => undefined);
            },
          });
        }
        openContextMenu(event, items);
      }}
      data-tip-heading={tip.heading}
      data-tip={tip.body}
    >
      <span className={`side-proxy-dot ${running ? "on" : ""}`} aria-hidden="true" />
      {collapsed ? (
        <button type="button" className="side-proxy-collapsed-control" aria-label="打开节点选择" onClick={(event) => { event.stopPropagation(); onOpenTab("nodes"); }} />
      ) : (
        <div className="side-proxy-copy">
          <button type="button" className="side-proxy-node" aria-label="打开节点选择" data-tip="点击查看并切换代理节点" onClick={(event) => { event.stopPropagation(); onOpenTab("nodes"); }}>
            {running ? <>{code && <CountryFlag code={code} size="xs" />}<span>{nodeLabel || "独立代理已启用"}</span></> : "独立代理未开启"}
          </button>
          {running ? (
            <div className="side-proxy-rates">
              <button
                type="button" className="side-proxy-throughput" data-tip="点击打开流量监控，查看实时流量和历史统计"
                aria-label={`打开流量监控，下载 ${fmtSideRate(summary?.downBps)}，上传 ${fmtSideRate(summary?.upBps)}`}
                onClick={(event) => { event.stopPropagation(); onOpenTab("monitor"); }}
              >
                <span className="rate-dl"><ArrowDown size={11} aria-hidden="true" /><span>{fmtSideRate(summary?.downBps)}</span></span>
                <span className="rate-ul"><ArrowUp size={11} aria-hidden="true" /><span>{fmtSideRate(summary?.upBps)}</span></span>
              </button>
              <button
                type="button" className={`side-proxy-delay tone-${tone}`}
                disabled={!node || testing} aria-busy={testing}
                aria-label={testing ? "正在测量当前节点延迟" : `重新测量当前节点延迟，当前 ${delayText}`}
                data-tip={node ? "点击重新测量当前节点延迟" : "当前节点尚未确定"}
                onClick={(event) => { event.stopPropagation(); void measureDelay(); }}
              >
                {testing ? <Loader2 size={12} className="spin" aria-hidden="true" /> : delayText}
              </button>
            </div>
          ) : <small>点击配置订阅与节点</small>}
        </div>
      )}
    </div>
  );
}
