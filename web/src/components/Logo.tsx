import { cn } from "@/lib/utils"

// The jove wordmark, set in the "Jove Wordmark" face (index.css). That font
// carries only these four letters, in one weight, so it can only ever spell
// "jove" and is never set bold.
export function Wordmark({ className }: { className?: string }) {
  return <span className={cn("font-brand font-normal tracking-[0.01em]", className)}>jove</span>
}

// The jove mark: Jupiter, its cloud bands cut as slits like a synthwave sun,
// with one moon, a runner, in the accent colour. Each band is its own path, so
// the mark needs no mask and draws the same in favicon.svg and the README logos.
// At 24px and below the thin slits blur, so `small` cuts two thicker ones.
const MARK = {
  full: {
    planet:
      "M5.02 16.4A10 10 0 0 1 24.98 16.4ZM5.02 17.6H24.98A10 10 0 0 1 24.66 19.6H5.34A10 10 0 0 1 5.02 17.6ZM5.92 21.2H24.08A10 10 0 0 1 23 23H7A10 10 0 0 1 5.92 21.2ZM20.86 25.1A10 10 0 0 1 9.14 25.1Z",
    moon: { cx: 26.6, cy: 6.4, r: 3 },
  },
  small: {
    planet:
      "M4.5 17.2A10.5 10.5 0 1 1 25.5 17.2ZM4.73 19.2H25.27A10.5 10.5 0 0 1 24.23 22H5.77A10.5 10.5 0 0 1 4.73 19.2ZM22.24 24.6A10.5 10.5 0 0 1 7.76 24.6Z",
    moon: { cx: 27, cy: 6, r: 3.3 },
  },
}

export function Logo({ className, small = false }: { className?: string; small?: boolean }) {
  const mark = small ? MARK.small : MARK.full
  return (
    <svg viewBox="0 0 32 32" className={className} aria-hidden="true">
      <path d={mark.planet} className="fill-foreground" />
      <circle {...mark.moon} className="fill-primary" />
    </svg>
  )
}
