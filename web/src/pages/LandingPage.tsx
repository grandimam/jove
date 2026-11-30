import { ArrowRight } from "lucide-react"
import { useEffect, useLayoutEffect, useRef, useState, type CSSProperties, type ReactNode } from "react"
import { CopyCommand } from "@/components/CopyCommand"
import { Avatar, PriorityIcon, StatusIcon } from "@/components/icons"
import { Logo } from "@/components/Logo"
import { Button } from "@/components/ui/button"
import { cn } from "@/lib/utils"

const REPO = "https://github.com/grandimam/jove"
const INSTALL = "curl -fsSL https://jove.run/install.sh | sh"
const SIGN_IN = "/auth/github/login?return_to=%2F"
const EASE = "cubic-bezier(0.2, 0.7, 0.2, 1)"
const reducedMotion = () => window.matchMedia("(prefers-reduced-motion: reduce)").matches

// LandingPage is jove.run's front page for signed-out visitors. Signed-in
// people see their groups at the same address; self-hosted servers skip it.
export function LandingPage() {
  return (
    <div className="min-h-svh overflow-x-clip bg-background text-foreground">
      <Nav />
      <main>
        <Hero />
        <Session />
        <Principle />
        <Glance />
        <Details />
        <Closing />
      </main>
      <Footer />
    </div>
  )
}

/* ---------------------------------------------------------------- motion */

function useInView<T extends HTMLElement>(threshold = 0.2) {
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

function Reveal({ children, delay = 0, className }: { children: ReactNode; delay?: number; className?: string }) {
  const [ref, visible] = useInView<HTMLDivElement>(0.15)
  return (
    <div ref={ref} data-visible={visible} className={cn("reveal", className)} style={{ "--delay": `${delay}ms` } as CSSProperties}>
      {children}
    </div>
  )
}

function Wrap({ children, className }: { children: ReactNode; className?: string }) {
  return <div className={cn("mx-auto w-full max-w-6xl px-5 sm:px-8", className)}>{children}</div>
}

/* ------------------------------------------------------------------- nav */

function Nav() {
  return (
    <header className="sticky top-0 z-30 border-b border-transparent bg-background/75 backdrop-blur-md [@supports(animation-timeline:scroll())]:border-border">
      <Wrap className="flex h-14 items-center gap-7">
        <a href="/" className="flex items-center gap-2 text-[15px] font-semibold tracking-tight">
          <Logo small className="size-6" />
          jove
        </a>
        <nav className="hidden items-center gap-6 text-[13px] text-muted-foreground md:flex">
          <a href="/explore" className="transition-colors hover:text-foreground">Explore</a>
          <a href="#details" className="transition-colors hover:text-foreground">Details</a>
          <a href={REPO} className="transition-colors hover:text-foreground">GitHub</a>
        </nav>
        <div className="ml-auto flex items-center gap-1">
          <Button asChild variant="ghost" size="sm" className="text-muted-foreground">
            <a href={SIGN_IN}>Sign in</a>
          </Button>
          <Button asChild size="sm">
            <a href={SIGN_IN}>Start a group</a>
          </Button>
        </div>
      </Wrap>
    </header>
  )
}

/* ------------------------------------------------------------------ hero */

function Hero() {
  return (
    <section className="relative pt-20 pb-24 sm:pt-28">
      <Orbits />
      <Wrap className="relative">
        <Reveal>
          <p className="text-[13px] text-muted-foreground">
            Open source · <a href="/explore" className="underline-offset-4 hover:text-foreground hover:underline">public groups on jove.run</a>
          </p>
        </Reveal>
        <Reveal delay={80}>
          <h1 className="mt-5 max-w-4xl text-[clamp(2.6rem,7vw,5.2rem)] leading-[0.98] font-semibold tracking-[-0.045em]">
            Pool your group's
            <br />
            coding agents.
          </h1>
        </Reveal>
        <Reveal delay={160}>
          <p className="mt-7 max-w-xl text-[17px] leading-relaxed text-muted-foreground">
            Everyone brings their own agent and their own subscription. jove keeps one board, hands each task to a free
            runner, and brings the work back for review.
          </p>
        </Reveal>
        <Reveal delay={240} className="mt-9 flex flex-col gap-3 sm:flex-row sm:items-center">
          <Button asChild size="lg" className="h-11 px-5 text-[15px]">
            <a href={SIGN_IN}>
              Start a group <ArrowRight />
            </a>
          </Button>
          <CopyCommand command={INSTALL} className="h-11 items-center border-dashed bg-transparent sm:w-[370px]" />
        </Reveal>
        <Reveal delay={360} className="mt-16">
          <LiveBoard />
        </Reveal>
      </Wrap>
    </section>
  )
}

// Orbits: the mark's idea, drawn large and faint behind the hero. Jove is
// Jupiter; the runners are its moons.
function Orbits() {
  return (
    <svg
      aria-hidden="true"
      viewBox="0 0 800 800"
      className="pointer-events-none absolute top-[-180px] right-[-260px] hidden size-[820px] text-foreground lg:block"
    >
      {[360, 280, 200].map((r, i) => (
        <g key={r} className="spin-slow" style={{ transformOrigin: "400px 400px", animationDuration: `${80 + i * 40}s`, animationDirection: i % 2 ? "reverse" : "normal" }}>
          <circle cx="400" cy="400" r={r} fill="none" stroke="currentColor" strokeOpacity={0.07} />
          <circle cx={400 + r} cy="400" r={i === 1 ? 7 : 4} className={i === 1 ? "fill-primary" : "fill-foreground/25"} />
        </g>
      ))}
      <circle cx="400" cy="400" r="70" className="fill-foreground/[0.04]" />
    </svg>
  )
}

/* ------------------------------------------------------- the live board */

type Card = { id: number; title: string; tag: string; status: "queued" | "running" | "review" | "done"; runner?: string; pr?: number; high?: boolean }

const RUNNERS = ["ben/pc", "chen/laptop", "aisha/macbook"]
const MORE = [
  { title: "Cache recipe images", tag: "perf" },
  { title: "Translate the README", tag: "docs" },
  { title: "Rate limit the public API", tag: "security" },
  { title: "Weekly meal planner", tag: "frontend" },
  { title: "Import from URL", tag: "backend" },
]
const COLUMNS: { status: Card["status"]; title: string }[] = [
  { status: "queued", title: "Queued" },
  { status: "running", title: "Running" },
  { status: "review", title: "In review" },
  { status: "done", title: "Done" },
]

// step moves the board one beat forward: a review is approved, a run
// finishes, or a free runner claims the next task.
function step(cards: Card[], beat: number): Card[] {
  const next = cards.map((c) => ({ ...c }))
  const first = (s: Card["status"]) => next.find((c) => c.status === s)
  const review = first("review")
  const running = first("running")
  const queued = first("queued")
  if (beat % 3 === 0 && review) {
    review.status = "done"
    const done = next.filter((c) => c.status === "done")
    if (done.length > 2) next.splice(next.indexOf(done[0]), 1)
    const more = MORE[beat % MORE.length]
    next.push({ id: 100 + beat, ...more, status: "queued" })
  } else if (beat % 3 === 1 && running) {
    running.status = "review"
    running.pr = 14 + beat
  } else if (queued) {
    queued.status = "running"
    queued.runner = RUNNERS[beat % RUNNERS.length]
  }
  return next
}

function LiveBoard() {
  const [cards, setCards] = useState<Card[]>([
    { id: 1, title: "Add search by ingredient", tag: "backend", status: "running", runner: "ben/pc" },
    { id: 2, title: "Paginate the recipes API", tag: "backend", status: "queued", high: true },
    { id: 3, title: "Dark mode toggle", tag: "frontend", status: "queued" },
    { id: 4, title: "Fix login crash", tag: "auth", status: "review", runner: "aisha/macbook", pr: 12 },
    { id: 5, title: "Nutrition facts panel", tag: "frontend", status: "done", runner: "chen/laptop" },
  ])
  const nodes = useRef(new Map<number, HTMLElement>())
  const before = useRef(new Map<number, DOMRect>())
  const [ref, visible] = useInView<HTMLDivElement>(0.3)

  useEffect(() => {
    if (!visible || reducedMotion()) return
    let beat = 0
    const t = setInterval(() => {
      before.current = new Map([...nodes.current].map(([id, el]) => [id, el.getBoundingClientRect()]))
      setCards((c) => step(c, ++beat))
    }, 2200)
    return () => clearInterval(t)
  }, [visible])

  // FLIP: each card glides from where it was to where it is now.
  useLayoutEffect(() => {
    nodes.current.forEach((el, id) => {
      const was = before.current.get(id)
      if (!was) {
        if (before.current.size) el.animate([{ opacity: 0, transform: "translateY(-8px)" }, { opacity: 1, transform: "none" }], { duration: 500, easing: EASE })
        return
      }
      const now = el.getBoundingClientRect()
      const dx = was.left - now.left
      const dy = was.top - now.top
      if (dx || dy) el.animate([{ transform: `translate(${dx}px, ${dy}px)` }, { transform: "none" }], { duration: 700, easing: EASE })
    })
  }, [cards])

  return (
    <div ref={ref} className="overflow-hidden rounded-xl border bg-card shadow-[0_30px_80px_-30px_rgb(0_0_0/0.25)]">
      <div className="flex h-10 items-center gap-2 border-b px-4 text-xs text-muted-foreground">
        <span>weekend-hackers</span>
        <span>/</span>
        <span className="font-medium text-foreground">recipe-app</span>
        <span className="ml-auto inline-flex items-center gap-1.5">
          <span className="size-1.5 rounded-full bg-review" /> 3 runners online
        </span>
      </div>
      <div className="grid grid-cols-2 gap-2 p-3 md:grid-cols-4">
        {COLUMNS.map((col) => (
          <div key={col.status} className={cn("min-h-60 rounded-lg bg-muted/50 p-1.5", (col.status === "queued" || col.status === "done") && "hidden md:block")}>
            <div className="flex items-center gap-2 px-2 py-1.5 text-xs font-medium">
              <StatusIcon status={col.status} />
              {col.title}
              <span className="text-muted-foreground tabular-nums">{cards.filter((c) => c.status === col.status).length}</span>
            </div>
            <div className="flex flex-col gap-1.5">
              {cards
                .filter((c) => c.status === col.status)
                .map((c) => (
                  <div
                    key={c.id}
                    ref={(el) => {
                      if (el) nodes.current.set(c.id, el)
                      else nodes.current.delete(c.id)
                    }}
                    className="rounded-md border bg-card px-2.5 py-2 shadow-xs"
                  >
                    <div className="flex items-center gap-2 text-[11px] text-muted-foreground">
                      <span className="tabular-nums">#{c.id > 99 ? c.id - 80 : c.id + 40}</span>
                      {c.status === "running" && c.runner && (
                        <span className="ml-auto flex items-center gap-1">
                          {c.runner}
                          <Avatar name={c.runner} className="size-3.5 text-[8px]" />
                        </span>
                      )}
                      {c.status === "review" && c.pr && <span className="ml-auto">PR #{c.pr}</span>}
                    </div>
                    <div className="mt-1 flex items-start gap-1.5">
                      <StatusIcon status={c.status} className="mt-[1px] size-3" />
                      <span className="text-xs leading-snug font-medium">{c.title}</span>
                    </div>
                    <div className="mt-1.5 flex items-center gap-1.5">
                      <PriorityIcon priority={c.high ? "high" : "normal"} className="size-3" />
                      <span className="rounded-full border px-1.5 text-[10px] text-muted-foreground">{c.tag}</span>
                    </div>
                  </div>
                ))}
            </div>
          </div>
        ))}
      </div>
    </div>
  )
}

/* -------------------------------------------------------------- session */

const SESSION: { text: string; tone?: "cmd" | "ok" | "dim" }[] = [
  { text: "$ curl -fsSL https://jove.run/install.sh | sh", tone: "cmd" },
  { text: "✓ Installed jove v0.1.0 to /usr/local/bin/jove", tone: "ok" },
  { text: "$ jove login", tone: "cmd" },
  { text: "  Open https://jove.run/activate and enter the code: KQ7M-4XPD", tone: "dim" },
  { text: "✓ Signed in to https://jove.run as ben", tone: "ok" },
  { text: "$ jove runner start -p weekend-hackers/recipe-app", tone: "cmd" },
  { text: "✓ runner ben/pc is up · serving weekend-hackers/recipe-app", tone: "ok" },
  { text: "14:02:11  → claimed recipe-app#42  Add search by ingredient" },
  { text: "14:02:12    reading the spec", tone: "dim" },
  { text: "14:09:48  ✓ done recipe-app#42 in 7m 36s", tone: "ok" },
]

function Session() {
  const [ref, visible] = useInView<HTMLDivElement>(0.35)
  const [shown, setShown] = useState(0)
  useEffect(() => {
    if (!visible) return
    if (reducedMotion()) return setShown(SESSION.length)
    const t = setInterval(() => setShown((n) => (n >= SESSION.length ? n : n + 1)), 420)
    return () => clearInterval(t)
  }, [visible])

  return (
    <section className="border-t py-24 sm:py-32">
      <Wrap className="grid items-center gap-14 lg:grid-cols-[1.15fr_1fr]">
        <div ref={ref} className="overflow-hidden rounded-xl border bg-[#0f1012] text-[#d7d8db] shadow-[0_30px_80px_-30px_rgb(0_0_0/0.35)]">
          <div className="flex h-9 items-center gap-1.5 border-b border-white/10 px-4">
            {[0, 1, 2].map((i) => (
              <span key={i} className="size-2.5 rounded-full bg-white/15" />
            ))}
            <span className="ml-3 text-[11px] text-white/40">ben@pc — zsh</span>
          </div>
          <pre className="min-h-[300px] overflow-x-auto p-5 font-mono text-[12.5px] leading-[1.75]">
            {SESSION.slice(0, shown).map((l, i) => (
              <div key={i} className={cn(l.tone === "cmd" && "text-white", l.tone === "ok" && "text-[#7fd1a7]", l.tone === "dim" && "text-white/45")}>
                {l.text}
              </div>
            ))}
            {shown < SESSION.length && <span className="caret inline-block h-4 w-2 translate-y-0.5 bg-white/70" />}
          </pre>
        </div>
        <div>
          <Reveal>
            <h2 className="text-[clamp(1.8rem,3.4vw,2.6rem)] leading-[1.05] font-semibold tracking-[-0.035em]">
              Three commands from a laptop to the board.
            </h2>
          </Reveal>
          <div className="mt-8 grid gap-6 text-[15px] leading-relaxed text-muted-foreground">
            <Reveal delay={80}>
              <p>
                <span className="font-medium text-foreground">Install one binary</span> for macOS or Linux. It's the CLI,
                the runner and the server in one file.
              </p>
            </Reveal>
            <Reveal delay={160}>
              <p>
                <span className="font-medium text-foreground">Sign in through your browser.</span> The terminal shows a
                code; you approve it on jove.run, and this machine gets its own token you can revoke.
              </p>
            </Reveal>
            <Reveal delay={240}>
              <p>
                <span className="font-medium text-foreground">Start a runner.</span> It claims a task, keeps a heartbeat,
                and if your laptop sleeps, the task quietly returns to the queue for someone else.
              </p>
            </Reveal>
          </div>
        </div>
      </Wrap>
    </section>
  )
}

/* ------------------------------------------------------------ principle */

function Principle() {
  return (
    <section className="border-t bg-sidebar py-24 sm:py-32">
      <Wrap>
        <Reveal>
          <h2 className="max-w-4xl text-[clamp(2.2rem,5.5vw,4.2rem)] leading-[1] font-semibold tracking-[-0.045em]">
            Pool the work, <span className="text-muted-foreground">never the credentials.</span>
          </h2>
        </Reveal>
        <div className="mt-14 grid items-center gap-12 lg:grid-cols-[1fr_1.1fr]">
          <Reveal delay={100}>
            <div className="grid max-w-md gap-5 text-[15px] leading-relaxed text-muted-foreground">
              <p>
                jove never stores, proxies or shares anyone's model login. Each subscription only ever serves its owner,
                on projects they chose to join.
              </p>
              <p>
                Runners call out to jove, so they work from behind any router with no open ports. Work comes back for
                review, and nothing lands without a person approving it.
              </p>
            </div>
          </Reveal>
          <Reveal delay={200}>
            <FlowDiagram />
          </Reveal>
        </div>
      </Wrap>
    </section>
  )
}

// FlowDiagram: tasks travel to the laptop, results travel back; the agent's
// login stays where it is.
function FlowDiagram() {
  return (
    <svg viewBox="0 0 560 240" className="w-full text-foreground" role="img" aria-label="Tasks go from jove to your laptop and results come back. Your agent's login never leaves your laptop.">
      <rect x="1" y="40" width="200" height="160" rx="14" className="fill-card stroke-border" />
      <text x="24" y="74" className="fill-current text-[13px] font-semibold">Your laptop</text>
      <text x="24" y="96" className="fill-muted-foreground text-[12px]">runner + your agent</text>
      <rect x="24" y="126" width="152" height="46" rx="8" className="fill-muted stroke-border" />
      <path d="M44 146v-5a7 7 0 0 1 14 0v5" fill="none" className="stroke-primary" strokeWidth="2" />
      <rect x="40" y="146" width="22" height="16" rx="3" className="fill-primary" />
      <text x="72" y="150" className="fill-current text-[12px] font-medium">agent login</text>
      <text x="72" y="164" className="fill-muted-foreground text-[11px]">stays here</text>

      <rect x="359" y="40" width="200" height="160" rx="14" className="fill-card stroke-border" />
      <text x="382" y="74" className="fill-current text-[13px] font-semibold">jove</text>
      <text x="382" y="96" className="fill-muted-foreground text-[12px]">the group's board</text>
      {[0, 1, 2].map((i) => (
        <rect key={i} x={382 + i * 54} y="126" width="46" height="46" rx="7" className="fill-muted stroke-border" />
      ))}

      <path d="M352 104 H210" className="flow stroke-primary" strokeWidth="2" fill="none" />
      <text x="281" y="94" textAnchor="middle" className="fill-muted-foreground text-[11px]">tasks</text>
      <path d="M210 148 H352" className="flow stroke-review" strokeWidth="2" fill="none" />
      <text x="281" y="168" textAnchor="middle" className="fill-muted-foreground text-[11px]">results for review</text>
    </svg>
  )
}

/* ---------------------------------------------------------------- glance */

function Glance() {
  const [ref, visible] = useInView<HTMLDivElement>(0.15)
  return (
    <section className="border-t py-24 sm:py-32">
      <Wrap>
        <Reveal className="flex flex-wrap items-end justify-between gap-6">
          <h2 className="max-w-xl text-[clamp(1.8rem,3.4vw,2.6rem)] leading-[1.05] font-semibold tracking-[-0.035em]">
            The whole group, at a glance.
          </h2>
          <p className="max-w-sm text-[15px] text-muted-foreground">
            Who picked up what, what's waiting, what needs a review, and how fast the queue moves.
          </p>
        </Reveal>
        <div ref={ref} data-visible={visible} className="tilt mt-12 overflow-hidden rounded-xl border shadow-[0_40px_100px_-40px_rgb(0_0_0/0.35)]">
          <img src="/board-light.png" alt="A jove board with queued, running, in review and done columns" className="block w-full dark:hidden" />
          <img src="/board-dark.png" alt="A jove board with queued, running, in review and done columns" className="hidden w-full dark:block" />
        </div>
      </Wrap>
    </section>
  )
}

/* --------------------------------------------------------------- details */

const DETAILS: { term: string; body: string; soon?: boolean }[] = [
  { term: "Leases", body: "A claim lasts 60 seconds and a runner renews it every 20. A crashed or sleeping laptop hands its task back on its own." },
  { term: "One binary", body: "The CLI, runner, server and web app in one file, for macOS and Linux on Intel and ARM." },
  { term: "Scriptable", body: "Every command takes --json, so scripts and agents can drive jove as easily as people." },
  { term: "Insights", body: "Per group and per project: tasks finished, success rate, time in the queue and agent time." },
  { term: "Public groups", body: "Open-source projects post a board on jove.run. Anyone can join and lend their agent's time." },
  { term: "Your agent", body: "Claude Code, Codex, opencode and Gemini CLI, each through a small adapter.", soon: true },
  { term: "Self-hosting", body: "The same binary on your own server. Setup registers your own GitHub App in one click." },
  { term: "Open source", body: "MIT licensed. Read the code, run it, change it." },
]

function Details() {
  return (
    <section id="details" className="border-t py-24 sm:py-32">
      <Wrap className="grid gap-12 lg:grid-cols-[1fr_2fr]">
        <Reveal>
          <h2 className="text-[clamp(1.8rem,3.4vw,2.6rem)] leading-[1.05] font-semibold tracking-[-0.035em]">The details</h2>
          <p className="mt-4 max-w-xs text-[15px] text-muted-foreground">What you get today, and the one thing still on its way.</p>
        </Reveal>
        <dl className="grid sm:grid-cols-2 sm:gap-x-12">
          {DETAILS.map((d, i) => (
            <Reveal key={d.term} delay={(i % 2) * 80} className="border-t py-5">
              <dt className="flex items-center gap-2 text-[15px] font-medium">
                {d.term}
                {d.soon && <span className="rounded-full border px-2 text-[11px] font-normal text-muted-foreground">coming</span>}
              </dt>
              <dd className="mt-1.5 text-[14px] leading-relaxed text-muted-foreground">{d.body}</dd>
            </Reveal>
          ))}
        </dl>
      </Wrap>
    </section>
  )
}

/* --------------------------------------------------------------- closing */

function Closing() {
  return (
    <section className="relative overflow-hidden border-t py-28 sm:py-36">
      <Wrap className="relative">
        <Reveal>
          <h2 className="max-w-3xl text-[clamp(2.4rem,6vw,4.6rem)] leading-[0.98] font-semibold tracking-[-0.045em]">
            Bring your agent.
            <br />
            <span className="text-muted-foreground">Ship together.</span>
          </h2>
        </Reveal>
        <Reveal delay={120} className="mt-10 flex flex-col gap-3 sm:flex-row sm:items-center">
          <Button asChild size="lg" className="h-11 px-5 text-[15px]">
            <a href={SIGN_IN}>
              Start a group <ArrowRight />
            </a>
          </Button>
          <Button asChild size="lg" variant="ghost" className="h-11 px-5 text-[15px] text-muted-foreground">
            <a href="/explore">Browse public groups</a>
          </Button>
        </Reveal>
      </Wrap>
    </section>
  )
}

function Footer() {
  return (
    <footer className="border-t py-8">
      <Wrap className="flex flex-wrap items-center gap-x-6 gap-y-2 text-[13px] text-muted-foreground">
        <span className="flex items-center gap-2 font-medium text-foreground">
          <Logo small className="size-5" /> jove
        </span>
        <a href="/explore" className="hover:text-foreground">Explore</a>
        <a href={REPO} className="hover:text-foreground">GitHub</a>
        <a href="/install.sh" className="hover:text-foreground">Install script</a>
        <a href={`${REPO}/blob/main/LICENSE`} className="hover:text-foreground">MIT license</a>
        <span className="ml-auto">Jove is Jupiter. The runners are its moons.</span>
      </Wrap>
    </footer>
  )
}
