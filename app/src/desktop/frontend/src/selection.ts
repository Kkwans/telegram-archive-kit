export function applyRangeSelect<T>(
  orderedIds: readonly T[],
  anchorId: T | null,
  clickedId: T,
  shiftKey: boolean,
  current: ReadonlySet<T>
): { next: Set<T>; anchor: T } {
  const next = new Set(current);
  const shouldSelect = !current.has(clickedId);
  if (shiftKey && anchorId !== null) {
    const a = orderedIds.indexOf(anchorId);
    const b = orderedIds.indexOf(clickedId);
    if (a >= 0 && b >= 0) {
      const start = Math.min(a, b);
      const end = Math.max(a, b);
      for (let i = start; i <= end; i++) {
        if (shouldSelect) next.add(orderedIds[i]);
        else next.delete(orderedIds[i]);
      }
      return { next, anchor: clickedId };
    }
  }
  if (shouldSelect) next.add(clickedId);
  else next.delete(clickedId);
  return { next, anchor: clickedId };
}

export function invertSelection<T>(visibleIds: readonly T[], current: ReadonlySet<T>): Set<T> {
  const next = new Set(current);
  for (const id of visibleIds) {
    if (next.has(id)) next.delete(id);
    else next.add(id);
  }
  return next;
}
