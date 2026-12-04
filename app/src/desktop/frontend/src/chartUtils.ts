export interface ChartPoint {
  x: number;
  y: number;
}

// Clean human-friendly speed/rate Y-axis ceilings (bytes per second).
const RATE_STEPS_BPS = [
  64 * 1024,          // 64 KB/s
  128 * 1024,         // 128 KB/s
  256 * 1024,         // 256 KB/s
  512 * 1024,         // 512 KB/s
  1 * 1024 * 1024,    // 1 MB/s
  2 * 1024 * 1024,    // 2 MB/s
  4 * 1024 * 1024,    // 4 MB/s
  8 * 1024 * 1024,    // 8 MB/s
  12 * 1024 * 1024,   // 12 MB/s
  20 * 1024 * 1024,   // 20 MB/s
  32 * 1024 * 1024,   // 32 MB/s
  50 * 1024 * 1024,   // 50 MB/s
  80 * 1024 * 1024,   // 80 MB/s
  120 * 1024 * 1024,  // 120 MB/s
  200 * 1024 * 1024,  // 200 MB/s
  400 * 1024 * 1024,  // 400 MB/s
  1024 * 1024 * 1024, // 1 GB/s
];

/**
 * Picks a clean discrete Y-axis ceiling for byte-per-second charts so ticks
 * always land on round numbers (e.g. 0 / 2 MB/s / 4 MB/s / 6 MB/s / 8 MB/s).
 * When `previousCeiling` is passed, applies hysteresis so the axis does not
 * oscillate up and down every second when traffic fluctuates near a boundary.
 */
export function pickSteppedRateCeiling(peakBps: number, minCeilingBps: number, previousCeiling?: number): number {
  const floor = Math.max(minCeilingBps, RATE_STEPS_BPS[0]);
  const need = Math.max(peakBps * 1.12, floor);

  // Pick the smallest step >= need.
  let target = RATE_STEPS_BPS[RATE_STEPS_BPS.length - 1];
  for (const step of RATE_STEPS_BPS) {
    if (step >= need) {
      target = step;
      break;
    }
  }
  if (need > target) {
    const mb = Math.ceil(need / (100 * 1024 * 1024)) * 100;
    target = mb * 1024 * 1024;
  }

  if (previousCeiling && previousCeiling >= floor) {
    // Scale up immediately if peak exceeds 92% of current ceiling.
    if (peakBps > previousCeiling * 0.92) {
      return Math.max(target, previousCeiling);
    }
    // Scale down only if peak dropped well below the next lower ceiling (< 62%)
    // so historical curves stay rock-steady instead of jumping every second.
    if (target < previousCeiling && peakBps > target * 0.62) {
      return previousCeiling;
    }
  }
  return target;
}

/**
 * Generates a monotone cubic Hermite (Fritsch-Carlson) SVG path that produces
 * smooth, natural-looking curves without artificial overshoot below zero or
 * above local peaks.
 */
export function buildSmoothLinePath(pts: ChartPoint[], minY: number, maxY: number): string {
  const n = pts.length;
  if (n === 0) return "";
  if (n === 1) return `M ${pts[0].x.toFixed(1)},${pts[0].y.toFixed(1)}`;
  if (n === 2) {
    return `M ${pts[0].x.toFixed(1)},${pts[0].y.toFixed(1)} L ${pts[1].x.toFixed(1)},${pts[1].y.toFixed(1)}`;
  }

  const dx = new Array<number>(n - 1);
  const dy = new Array<number>(n - 1);
  const slope = new Array<number>(n - 1);
  for (let i = 0; i < n - 1; i++) {
    dx[i] = pts[i + 1].x - pts[i].x;
    dy[i] = pts[i + 1].y - pts[i].y;
    slope[i] = dx[i] !== 0 ? dy[i] / dx[i] : 0;
  }

  const tangents = new Array<number>(n);
  tangents[0] = slope[0];
  tangents[n - 1] = slope[n - 2];
  for (let i = 1; i < n - 1; i++) {
    if (slope[i - 1] * slope[i] <= 0) {
      tangents[i] = 0;
    } else {
      tangents[i] = (slope[i - 1] + slope[i]) / 2;
    }
  }

  // Fritsch-Carlson monotonicity clamp
  for (let i = 0; i < n - 1; i++) {
    if (slope[i] === 0) {
      tangents[i] = 0;
      tangents[i + 1] = 0;
    } else {
      const a = tangents[i] / slope[i];
      const b = tangents[i + 1] / slope[i];
      const mag = Math.hypot(a, b);
      if (mag > 3) {
        const scale = 3 / mag;
        tangents[i] = scale * a * slope[i];
        tangents[i + 1] = scale * b * slope[i];
      }
    }
  }

  const clampY = (y: number) => Math.max(minY, Math.min(maxY, y));
  let d = `M ${pts[0].x.toFixed(1)},${pts[0].y.toFixed(1)}`;
  for (let i = 0; i < n - 1; i++) {
    const step = dx[i] / 3;
    const c1x = pts[i].x + step;
    const c1y = clampY(pts[i].y + tangents[i] * step);
    const c2x = pts[i + 1].x - step;
    const c2y = clampY(pts[i + 1].y - tangents[i + 1] * step);
    d += ` C ${c1x.toFixed(1)},${c1y.toFixed(1)} ${c2x.toFixed(1)},${c2y.toFixed(1)} ${pts[i + 1].x.toFixed(1)},${pts[i + 1].y.toFixed(1)}`;
  }
  return d;
}

export function buildSmoothAreaPath(pts: ChartPoint[], baseY: number, minY: number, maxY: number): string {
  if (pts.length < 2) return "";
  const line = buildSmoothLinePath(pts, minY, maxY);
  const last = pts[pts.length - 1];
  const first = pts[0];
  return `${line} L ${last.x.toFixed(1)},${baseY.toFixed(1)} L ${first.x.toFixed(1)},${baseY.toFixed(1)} Z`;
}
