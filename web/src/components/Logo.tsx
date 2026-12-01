import { cn } from "@/lib/utils"

// The jove wordmark, set in the "Jove Wordmark" face (index.css). That font
// carries only these four letters, in one weight, so it can only ever spell
// "jove" and is never set bold.
export function Wordmark({ className }: { className?: string }) {
  return <span className={cn("font-brand font-normal tracking-[0.01em]", className)}>jove</span>
}

// The jove mark: Jupiter, its cloud bands cut as slits like a synthwave sun.
// Each band is its own path, so the mark needs no mask and draws the same in
// favicon.svg and the README logos. The planet is centred on (15, 17), so the
// viewBox is shifted to centre it. At 24px and below the thin slits blur, so
// `small` cuts two thicker ones.
const MARK = {
  full: "M5.02 16.4A10 10 0 0 1 24.98 16.4ZM5.02 17.6H24.98A10 10 0 0 1 24.66 19.6H5.34A10 10 0 0 1 5.02 17.6ZM5.92 21.2H24.08A10 10 0 0 1 23 23H7A10 10 0 0 1 5.92 21.2ZM20.86 25.1A10 10 0 0 1 9.14 25.1Z",
  small:
    "M4.5 17.2A10.5 10.5 0 1 1 25.5 17.2ZM4.73 19.2H25.27A10.5 10.5 0 0 1 24.23 22H5.77A10.5 10.5 0 0 1 4.73 19.2ZM22.24 24.6A10.5 10.5 0 0 1 7.76 24.6Z",
}

export function Logo({ className, small = false }: { className?: string; small?: boolean }) {
  return (
    <svg viewBox="-1 1 32 32" className={className} aria-hidden="true">
      <path d={small ? MARK.small : MARK.full} className="fill-foreground" />
    </svg>
  )
}
