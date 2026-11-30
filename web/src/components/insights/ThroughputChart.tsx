import { useLayoutEffect, useRef, useState } from "react"
import type { DayStats } from "@/lib/types"

// ThroughputChart: tasks finished per day, completed stacked under failed.
// Marks follow the dataviz spec: columns capped at 24px, 4px rounded top,
// square at the baseline, a 2px surface gap between segments, hairline grid,
// and a per-column hover/focus tooltip (values lead, labels follow).

const HEIGHT = 200
const PAD = { top: 12, right: 8, bottom: 24, left: 32 }
const GAP = 2

const SERIES = [
  { key: "completed", label: "Completed", color: "var(--done)" },
  { key: "failed", label: "Failed", color: "var(--failed)" },
] as const

export function ThroughputChart({ days }: { days: DayStats[] }) {
  const ref = useRef<HTMLDivElement>(null)
  const width = useWidth(ref)
  const [active, setActive] = useState<number | null>(null)

  const n = days.length
  const plotW = Math.max(0, width - PAD.left - PAD.right)
  const plotH = HEIGHT - PAD.top - PAD.bottom
  const max = niceMax(Math.max(1, ...days.map((d) => d.completed + d.failed)))
  const ticks = [0, max / 2, max].filter((t) => Number.isInteger(t))
  const band = n > 0 ? plotW / n : 0
  const barW = Math.max(2, Math.min(24, band * 0.62))
  const y = (v: number) => (v / max) * plotH
  const base = PAD.top + plotH
  const labelEvery = Math.max(1, Math.ceil(n / 7))
  const empty = days.every((d) => d.completed + d.failed === 0)

  return (
    <div className="grid gap-3">
      <Legend />
      <div ref={ref} className="relative" onPointerLeave={() => setActive(null)}>
        {width > 0 && (
          <svg width={width} height={HEIGHT} role="img" aria-label="Tasks finished per day">
            {ticks.map((t) => (
              <g key={t}>
                <line x1={PAD.left} x2={width - PAD.right} y1={base - y(t)} y2={base - y(t)} stroke="var(--border)" strokeWidth={1} />
                <text x={PAD.left - 8} y={base - y(t)} dy="0.32em" textAnchor="end" className="fill-muted-foreground text-[11px] tabular-nums">
                  {t}
                </text>
              </g>
            ))}
            {days.map((d, i) => {
              const x = PAD.left + i * band + (band - barW) / 2
              const cH = y(d.completed)
              const fH = y(d.failed)
              const fBase = base - cH - (cH > 0 && fH > 0 ? GAP : 0)
              return (
                <g key={d.day} opacity={active === null || active === i ? 1 : 0.45}>
                  {cH > 0 && <path d={column(x, base, barW, cH, fH === 0)} fill={SERIES[0].color} />}
                  {fH > 0 && <path d={column(x, fBase, barW, fH, true)} fill={SERIES[1].color} />}
                  {i % labelEvery === 0 && (
                    <text x={x + barW / 2} y={HEIGHT - 6} textAnchor="middle" className="fill-muted-foreground text-[11px]">
                      {shortDate(d.day)}
                    </text>
                  )}
                  {/* The hit target is the whole column band, not just the bar. */}
                  <rect
                    x={PAD.left + i * band}
                    y={PAD.top}
                    width={band}
                    height={plotH}
                    fill="transparent"
                    tabIndex={0}
                    aria-label={`${longDate(d.day)}: ${d.completed} completed, ${d.failed} failed, ${d.created} created`}
                    className="outline-none focus-visible:stroke-ring"
                    onPointerEnter={() => setActive(i)}
                    onFocus={() => setActive(i)}
                    onBlur={() => setActive(null)}
                  />
                </g>
              )
            })}
          </svg>
        )}
        {empty && width > 0 && (
          <p className="pointer-events-none absolute inset-x-0 top-1/2 -translate-y-1/2 text-center text-xs text-muted-foreground">
            No finished tasks in this range yet
          </p>
        )}
        {active !== null && width > 0 && (
          <Tooltip day={days[active]} left={PAD.left + active * band + band / 2} width={width} />
        )}
      </div>
    </div>
  )
}

function Tooltip({ day, left, width }: { day: DayStats; left: number; width: number }) {
  const w = 168
  const x = Math.min(Math.max(left - w / 2, 0), width - w)
  return (
    <div
      className="pointer-events-none absolute top-0 z-10 rounded-md border bg-popover px-3 py-2 text-xs shadow-md"
      style={{ left: x, width: w }}
    >
      <div className="mb-1.5 font-medium">{longDate(day.day)}</div>
      {SERIES.map((s) => (
        <div key={s.key} className="flex items-center gap-2">
          <span className="h-0.5 w-3 rounded-full" style={{ background: s.color }} />
          <span className="font-semibold tabular-nums">{day[s.key]}</span>
          <span className="text-muted-foreground">{s.label.toLowerCase()}</span>
        </div>
      ))}
      <div className="mt-1 text-muted-foreground">
        <span className="tabular-nums">{day.created}</span> created
      </div>
    </div>
  )
}

function Legend() {
  return (
    <div className="flex items-center gap-4 text-xs text-muted-foreground">
      {SERIES.map((s) => (
        <span key={s.key} className="inline-flex items-center gap-1.5">
          <span className="h-0.5 w-3 rounded-full" style={{ background: s.color }} />
          {s.label}
        </span>
      ))}
    </div>
  )
}

// column draws a bar from `bottom` up `h` pixels, rounding the top corners
// when it's the top of the stack.
function column(x: number, bottom: number, w: number, h: number, roundTop: boolean) {
  const r = roundTop ? Math.min(4, w / 2, h) : 0
  const top = bottom - h
  return [
    `M${x},${bottom}`,
    `V${top + r}`,
    r ? `Q${x},${top} ${x + r},${top}` : "",
    `H${x + w - r}`,
    r ? `Q${x + w},${top} ${x + w},${top + r}` : "",
    `V${bottom}`,
    "Z",
  ].join("")
}

function niceMax(v: number) {
  if (v <= 4) return 4
  const pow = 10 ** Math.floor(Math.log10(v))
  for (const m of [1, 2, 2.5, 5, 10]) {
    const candidate = m * pow
    if (candidate >= v && Number.isInteger(candidate / 2)) return candidate
  }
  return 10 * pow
}

function parseDay(day: string) {
  const [y, m, d] = day.split("-").map(Number)
  return new Date(y, m - 1, d)
}

function shortDate(day: string) {
  return parseDay(day).toLocaleDateString(undefined, { month: "short", day: "numeric" })
}

function longDate(day: string) {
  return parseDay(day).toLocaleDateString(undefined, { weekday: "short", month: "short", day: "numeric" })
}

// useWidth measures the element once before paint, then follows resizes.
function useWidth(ref: React.RefObject<HTMLElement | null>) {
  const [width, setWidth] = useState(0)
  useLayoutEffect(() => {
    const el = ref.current
    if (!el) return
    setWidth(Math.floor(el.getBoundingClientRect().width))
    const ro = new ResizeObserver(([entry]) => setWidth(Math.floor(entry.contentRect.width)))
    ro.observe(el)
    return () => ro.disconnect()
  }, [ref])
  return width
}
