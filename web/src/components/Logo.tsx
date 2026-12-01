import { cn } from "@/lib/utils"

// The jove wordmark, set in the "Jove Wordmark" face (index.css). That font
// carries only these four letters, in one weight, so it can only ever spell
// "jove" and is never set bold.
export function Wordmark({ className }: { className?: string }) {
  return <span className={cn("font-brand font-normal tracking-[0.01em]", className)}>jove</span>
}

// The jove mark: a planet with its moons. Jove is Jupiter, and a group's
// runners circle its work. Below ~24px the faint orbit ring can't be seen, so
// `small` drops it and enlarges the moons instead.
export function Logo({ className, small = false }: { className?: string; small?: boolean }) {
  return (
    <svg viewBox="0 0 32 32" className={className} aria-hidden="true">
      {small ? (
        <>
          <circle cx="16" cy="16" r="8" className="fill-foreground" />
          <circle cx="25.6" cy="8.9" r="3.3" className="fill-primary" />
          <circle cx="6.9" cy="23.6" r="2.7" className="fill-foreground" />
          <circle cx="22.4" cy="26.8" r="2.1" className="fill-foreground" />
        </>
      ) : (
        <>
          <circle cx="16" cy="16" r="12" fill="none" strokeWidth="1.2" className="stroke-foreground opacity-25" />
          <circle cx="16" cy="16" r="7.5" className="fill-foreground" />
          <circle cx="25.8" cy="9.1" r="2.9" className="fill-primary" />
          <circle cx="6.8" cy="23.7" r="2.3" className="fill-foreground" />
          <circle cx="22" cy="26.4" r="1.8" className="fill-foreground" />
        </>
      )}
    </svg>
  )
}
