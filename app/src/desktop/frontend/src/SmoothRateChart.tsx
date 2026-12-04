import { useId, useMemo, useState, type PointerEvent as ReactPointerEvent, type ReactNode } from "react";
import { buildSmoothAreaPath, buildSmoothLinePath } from "./chartUtils";

export interface SmoothChartSeries {
  id: string;
  color: string;
  values: number[];
  strokeWidth?: number;
  fillOpacity?: number;
  dashed?: boolean;
}

export interface SmoothRateChartProps {
  /** Normalized X positions in [0, 100] matching the length of every series' values. */
  xCoords: number[];
  series: SmoothChartSeries[];
  /** Discrete stepped Y-axis ceiling (bytes/s). */
  maxY: number;
  formatY: (val: number) => string;
  xLabels: Array<{ pct: number; text: string }>;
  height?: number;
  ariaLabel?: string;
  renderTooltip?: (index: number) => ReactNode;
}

const Y_TICK_FRACTIONS = [0, 0.25, 0.5, 0.75, 1];

/**
 * Responsive smooth area/line chart that renders ALL text labels (Y-axis & X-axis)
 * and hover dots in native HTML outside the stretched SVG coordinate space.
 * This completely eliminates horizontal font stretching and oval marker distortion
 * at wide / fullscreen window widths while keeping strokes razor-sharp via
 * vector-effect="non-scaling-stroke".
 */
export function SmoothRateChart({
  xCoords,
  series,
  maxY,
  formatY,
  xLabels,
  height = 205,
  ariaLabel = "速率曲线",
  renderTooltip,
}: SmoothRateChartProps) {
  const uid = useId().replace(/:/g, "");
  const [hoverIdx, setHoverIdx] = useState<number | null>(null);

  const safeMax = Math.max(1, maxY);

  const computed = useMemo(() => {
    const yOf = (v: number) => 100 - Math.min(1, Math.max(0, v / safeMax)) * 100;
    return series.map((s) => {
      const pts = xCoords.map((x, i) => ({
        x,
        y: yOf(s.values[i] ?? 0),
      }));
      return {
        ...s,
        pts,
        linePath: buildSmoothLinePath(pts, 0, 100),
        areaPath: s.dashed ? "" : buildSmoothAreaPath(pts, 100, 0, 100),
      };
    });
  }, [xCoords, series, safeMax]);

  const onPointerMove = (e: ReactPointerEvent<HTMLDivElement>) => {
    if (!xCoords.length) return;
    const rect = e.currentTarget.getBoundingClientRect();
    if (!rect.width) return;
    const targetX = Math.max(0, Math.min(100, ((e.clientX - rect.left) / rect.width) * 100));
    let best = 0;
    let bestDiff = Infinity;
    for (let i = 0; i < xCoords.length; i++) {
      const diff = Math.abs(xCoords[i] - targetX);
      if (diff < bestDiff) {
        bestDiff = diff;
        best = i;
      }
    }
    setHoverIdx(best);
  };

  const activeIdx = hoverIdx !== null && hoverIdx < xCoords.length ? hoverIdx : null;
  const hoverX = activeIdx !== null ? xCoords[activeIdx] : 0;
  const tipPos = hoverX > 66 ? "flip" : hoverX < 28 ? "start" : "";

  return (
    <div className="src-root" style={{ ["--src-height" as string]: `${height}px` }}>
      <div className="src-body">
        <div className="src-y-axis" aria-hidden="true">
          {Y_TICK_FRACTIONS.map((f) => (
            <span key={f} style={{ top: `${(1 - f) * 100}%` }}>
              {formatY(safeMax * f)}
            </span>
          ))}
        </div>

        <div
          className="src-plot"
          onPointerMove={onPointerMove}
          onPointerLeave={() => setHoverIdx(null)}
        >
          <svg viewBox="0 0 100 100" preserveAspectRatio="none" aria-label={ariaLabel}>
            <defs>
              {computed.map((s) => (
                <linearGradient key={s.id} id={`src-grad-${uid}-${s.id}`} x1="0" y1="0" x2="0" y2="1">
                  <stop offset="0%" stopColor={s.color} stopOpacity={s.fillOpacity ?? 0.24} />
                  <stop offset="100%" stopColor={s.color} stopOpacity="0.01" />
                </linearGradient>
              ))}
            </defs>

            {Y_TICK_FRACTIONS.map((f) => (
              <line
                key={f}
                className="src-grid"
                x1="0"
                x2="100"
                y1={(1 - f) * 100}
                y2={(1 - f) * 100}
                vectorEffect="non-scaling-stroke"
              />
            ))}

            {computed.map((s) => (
              <g key={s.id}>
                {s.areaPath && <path d={s.areaPath} fill={`url(#src-grad-${uid}-${s.id})`} />}
                {s.linePath && (
                  <path
                    d={s.linePath}
                    fill="none"
                    stroke={s.color}
                    strokeWidth={s.strokeWidth ?? 2}
                    strokeDasharray={s.dashed ? "4 4" : undefined}
                    strokeLinecap="round"
                    strokeLinejoin="round"
                    vectorEffect="non-scaling-stroke"
                  />
                )}
              </g>
            ))}
          </svg>

          <div className="src-x-axis" aria-hidden="true">
            {xLabels.map((lbl, idx) => (
              <span
                key={`${idx}-${lbl.pct}`}
                className={lbl.pct <= 1 ? "start" : lbl.pct >= 99 ? "end" : ""}
                style={{ left: `${lbl.pct}%` }}
              >
                {lbl.text}
              </span>
            ))}
          </div>

          {activeIdx !== null && (
            <>
              <div className="src-crosshair" style={{ left: `${hoverX}%` }} />
              {computed.map((s) => {
                const pt = s.pts[activeIdx];
                if (!pt) return null;
                return (
                  <div
                    key={s.id}
                    className="src-dot"
                    style={{
                      left: `${pt.x}%`,
                      top: `${pt.y}%`,
                      background: s.color,
                    }}
                  />
                );
              })}
              {renderTooltip && (
                <div className={`src-tooltip ${tipPos}`} style={{ left: `${hoverX}%` }}>
                  {renderTooltip(activeIdx)}
                </div>
              )}
            </>
          )}
        </div>
      </div>
    </div>
  );
}
