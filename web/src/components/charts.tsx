import { useId, useMemo, useState } from 'react';
import { formatDate } from '@/lib/format';

/**
 * Lightweight SVG charts (no chart library): one series each, recessive grid,
 * 2px line / rounded bars, crosshair + tooltip on hover/focus, and a
 * screen-reader table carrying the same data.
 */

type Point = { label: string; value: number | null };

const W = 640;
const H = 200;
const PAD = { top: 12, right: 12, bottom: 24, left: 40 };

function niceTicks(min: number, max: number, count = 4): number[] {
  if (max <= min) return [min];
  const step = (max - min) / count;
  return Array.from({ length: count + 1 }, (_, i) => min + step * i);
}

function useHover(n: number) {
  const [idx, setIdx] = useState<number | null>(null);
  const onMove = (e: React.PointerEvent<SVGSVGElement>) => {
    const svg = e.currentTarget;
    if (n === 0) return;
    const r = svg.getBoundingClientRect();
    const x = ((e.clientX - r.left) / r.width) * W;
    const inner = W - PAD.left - PAD.right;
    const i = Math.round(((x - PAD.left) / inner) * (n - 1 || 1));
    setIdx(Math.max(0, Math.min(n - 1, i)));
  };
  const onKey = (e: React.KeyboardEvent) => {
    if (e.key === 'ArrowRight') setIdx((i) => Math.min(n - 1, (i ?? -1) + 1));
    else if (e.key === 'ArrowLeft') setIdx((i) => Math.max(0, (i ?? n) - 1));
    else if (e.key === 'Escape') setIdx(null);
  };
  return { idx, setIdx, onMove, onKey };
}

function Frame({
  title,
  points,
  format,
  children,
  hover,
}: {
  title: string;
  points: Point[];
  format: (v: number | null) => string;
  children: React.ReactNode;
  hover: ReturnType<typeof useHover>;
}) {
  const tableId = useId();
  const cur = hover.idx !== null ? points[hover.idx] : undefined;
  const inner = W - PAD.left - PAD.right;
  const xPct = hover.idx !== null && points.length > 1 ? ((PAD.left + (hover.idx / (points.length - 1)) * inner) / W) * 100 : 50;
  return (
    <figure className="relative m-0">
      <svg
        viewBox={`0 0 ${W} ${H}`}
        className="h-auto w-full touch-none select-none text-muted-foreground focus-visible:outline-2 focus-visible:outline-ring"
        role="img"
        aria-label={`${title}. Use left and right arrow keys to inspect days.`}
        aria-describedby={tableId}
        tabIndex={0}
        onPointerMove={hover.onMove}
        onPointerLeave={() => hover.setIdx(null)}
        onKeyDown={hover.onKey}
        onBlur={() => hover.setIdx(null)}
      >
        {children}
      </svg>
      {cur && (
        <div
          role="presentation"
          className="pointer-events-none absolute top-0 -translate-x-1/2 rounded-md border bg-popover px-2 py-1 text-xs shadow-md"
          style={{ left: `${Math.max(12, Math.min(88, xPct))}%` }}
        >
          <div className="text-muted-foreground">{formatDate(cur.label)}</div>
          <div className="font-semibold tabular-nums text-foreground">{format(cur.value)}</div>
        </div>
      )}
      <span aria-live="polite" className="sr-only">
        {cur ? `${formatDate(cur.label)}: ${format(cur.value)}` : ''}
      </span>
      <table id={tableId} className="sr-only">
        <caption>{title}</caption>
        <thead>
          <tr>
            <th scope="col">Day</th>
            <th scope="col">Value</th>
          </tr>
        </thead>
        <tbody>
          {points.map((p) => (
            <tr key={p.label}>
              <td>{p.label}</td>
              <td>{format(p.value)}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </figure>
  );
}

function Axes({ ticks, y, fmt, labels }: { ticks: number[]; y: (v: number) => number; fmt: (v: number) => string; labels: { x: number; text: string }[] }) {
  return (
    <g fontSize="10" fill="currentColor">
      {ticks.map((t) => (
        <g key={t}>
          <line x1={PAD.left} x2={W - PAD.right} y1={y(t)} y2={y(t)} stroke="currentColor" strokeOpacity="0.15" />
          <text x={PAD.left - 6} y={y(t)} textAnchor="end" dominantBaseline="middle">
            {fmt(t)}
          </text>
        </g>
      ))}
      {labels.map((l) => (
        <text key={l.text + l.x} x={l.x} y={H - 6} textAnchor="middle">
          {l.text}
        </text>
      ))}
    </g>
  );
}

function xLabels(points: Point[], x: (i: number) => number) {
  if (!points.length) return [];
  const idxs = points.length <= 2 ? points.map((_, i) => i) : [0, Math.floor((points.length - 1) / 2), points.length - 1];
  return idxs.map((i) => {
    const p = points[i]!;
    const d = new Date(p.label);
    const text = Number.isNaN(d.getTime()) ? p.label : d.toLocaleDateString(undefined, { month: 'short', day: 'numeric' });
    return { x: x(i), text };
  });
}

/** Line chart for a 0..100 percentage series; nulls render as gaps (no data, not zero). */
export function PercentLineChart({ title, points }: { title: string; points: Point[] }) {
  const hover = useHover(points.length);
  const { path, dots, min, x, y } = useMemo(() => {
    const vals = points.map((p) => p.value).filter((v): v is number => v !== null);
    const lo = vals.length ? Math.min(...vals) : 0;
    const min = Math.max(0, Math.floor((lo - 2) / 5) * 5);
    const inner = W - PAD.left - PAD.right;
    const x = (i: number) => PAD.left + (points.length > 1 ? (i / (points.length - 1)) * inner : inner / 2);
    const y = (v: number) => PAD.top + (1 - (v - min) / (100 - min || 1)) * (H - PAD.top - PAD.bottom);
    let path = '';
    let pen = false;
    const dots: { cx: number; cy: number }[] = [];
    points.forEach((p, i) => {
      if (p.value === null) {
        pen = false;
        return;
      }
      path += `${pen ? 'L' : 'M'}${x(i).toFixed(1)},${y(p.value).toFixed(1)}`;
      // isolated points (gap on both sides) would be invisible as a line → draw a dot
      const prev = points[i - 1]?.value ?? null;
      const next = points[i + 1]?.value ?? null;
      if (prev === null && next === null) dots.push({ cx: x(i), cy: y(p.value) });
      pen = true;
    });
    return { path, dots, min, x, y };
  }, [points]);
  const ticks = niceTicks(min, 100, 4);
  const cur = hover.idx !== null ? points[hover.idx] : undefined;
  return (
    <Frame title={title} points={points} hover={hover} format={(v) => (v === null ? 'No data' : `${v.toFixed(2)}%`)}>
      <Axes ticks={ticks} y={y} fmt={(t) => `${Math.round(t)}%`} labels={xLabels(points, x)} />
      <path d={path} fill="none" stroke="var(--color-chart-1)" strokeWidth="2" strokeLinejoin="round" strokeLinecap="round" />
      {dots.map((d) => (
        <circle key={`${d.cx}`} cx={d.cx} cy={d.cy} r="3" fill="var(--color-chart-1)" />
      ))}
      {hover.idx !== null && (
        <g>
          <line x1={x(hover.idx)} x2={x(hover.idx)} y1={PAD.top} y2={H - PAD.bottom} stroke="currentColor" strokeOpacity="0.4" strokeDasharray="3 3" />
          {cur?.value !== null && cur?.value !== undefined && (
            <circle cx={x(hover.idx)} cy={y(cur.value)} r="4.5" fill="var(--color-chart-1)" stroke="var(--color-card)" strokeWidth="2" />
          )}
        </g>
      )}
    </Frame>
  );
}

/** Bar chart for daily counts. */
export function CountBarChart({ title, points }: { title: string; points: Point[] }) {
  const hover = useHover(points.length);
  const max = Math.max(1, ...points.map((p) => p.value ?? 0));
  const top = max <= 4 ? 4 : Math.ceil(max / 4) * 4;
  const inner = W - PAD.left - PAD.right;
  const slot = points.length ? inner / points.length : inner;
  const bw = Math.max(2, slot - 2); // 2px surface gap between bars
  const x = (i: number) => PAD.left + slot * i + slot / 2;
  const y = (v: number) => PAD.top + (1 - v / top) * (H - PAD.top - PAD.bottom);
  const base = y(0);
  const ticks = niceTicks(0, top, 4);
  return (
    <Frame title={title} points={points} hover={hover} format={(v) => (v === null ? 'No data' : `${v} opened`)}>
      <Axes ticks={ticks} y={y} fmt={(t) => String(Math.round(t))} labels={xLabels(points, x)} />
      {points.map((p, i) => {
        const v = p.value ?? 0;
        if (v <= 0) return null;
        const h = Math.max(1, base - y(v));
        const r = Math.min(4, bw / 2, h);
        const x0 = x(i) - bw / 2;
        const yt = base - h;
        // rounded top corners only; anchored square to the baseline
        const d = `M${x0},${base}V${yt + r}Q${x0},${yt} ${x0 + r},${yt}H${x0 + bw - r}Q${x0 + bw},${yt} ${x0 + bw},${yt + r}V${base}Z`;
        return <path key={p.label} d={d} fill="var(--color-chart-1)" opacity={hover.idx === null || hover.idx === i ? 1 : 0.45} />;
      })}
      <line x1={PAD.left} x2={W - PAD.right} y1={base} y2={base} stroke="currentColor" strokeOpacity="0.35" />
    </Frame>
  );
}
