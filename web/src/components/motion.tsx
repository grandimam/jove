import { useEffect, useRef, useState, type CSSProperties, type ReactNode } from "react"
import { cn } from "@/lib/utils"

// Motion shared by the landing page and the app: content that rises into
// place as it comes into view, and the orbit motif behind a page's heading.
// Both stay still for people who ask for reduced motion (index.css).

export const EASE = "cubic-bezier(0.2, 0.7, 0.2, 1)"
export const reducedMotion = () => window.matchMedia("(prefers-reduced-motion: reduce)").matches

export function useInView<T extends HTMLElement>(threshold = 0.2) {
  const ref = useRef<T>(null)
  const [visible, setVisible] = useState(false)
  useEffect(() => {
    const el = ref.current
    if (!el) return
    if (reducedMotion()) return setVisible(true)
    const io = new IntersectionObserver(
      ([entry]) => {
        if (entry.isIntersecting) {
          setVisible(true)
          io.disconnect()
        }
      },
      { threshold },
    )
    io.observe(el)
    return () => io.disconnect()
  }, [threshold])
  return [ref, visible] as const
}

export function Reveal({ children, delay = 0, className }: { children: ReactNode; delay?: number; className?: string }) {
  const [ref, visible] = useInView<HTMLDivElement>(0.15)
  return (
    <div ref={ref} data-visible={visible} className={cn("reveal", className)} style={{ "--delay": `${delay}ms` } as CSSProperties}>
      {children}
    </div>
  )
}

// Orbits: the mark's idea, drawn large and faint. Jove is Jupiter; the
// runners are its moons, and one of them is in the brand colour. Place it
// with className (it's absolutely positioned and sized by the caller).
export function Orbits({ className }: { className?: string }) {
  return (
    <svg aria-hidden="true" viewBox="0 0 800 800" className={cn("pointer-events-none absolute text-foreground", className)}>
      {[360, 280, 200].map((r, i) => (
        <g
          key={r}
          className="spin-slow"
          style={{ transformOrigin: "400px 400px", animationDuration: `${80 + i * 40}s`, animationDirection: i % 2 ? "reverse" : "normal" }}
        >
          <circle cx="400" cy="400" r={r} fill="none" stroke="currentColor" strokeOpacity={0.07} />
          <circle cx={400 + r} cy="400" r={i === 1 ? 7 : 4} className={i === 1 ? "fill-primary" : "fill-foreground/25"} />
        </g>
      ))}
      <circle cx="400" cy="400" r="70" className="fill-foreground/[0.04]" />
    </svg>
  )
}
