import { ArrowRight, Box, Briefcase, ChevronRight, GitPullRequest, Globe, KeyRound, Users } from "lucide-react"
import { useEffect, useLayoutEffect, useRef, useState, type CSSProperties, type ReactNode } from "react"
import { CopyCommand } from "@/components/CopyCommand"
import { Avatar, PriorityIcon, StatusIcon } from "@/components/icons"
import { Logo, Wordmark } from "@/components/Logo"
import { REPO, SiteNav, Wrap } from "@/components/SiteNav"
import { Button } from "@/components/ui/button"
import { cn } from "@/lib/utils"

const INSTALL = "curl -fsSL https://jove.run/install.sh | sh"
const SIGN_IN = "/auth/github/login?return_to=%2F"
const EASE = "cubic-bezier(0.2, 0.7, 0.2, 1)"
const reducedMotion = () => window.matchMedia("(prefers-reduced-motion: reduce)").matches

// LandingPage is jove.run's front page for signed-out visitors. Signed-in
// people see their groups at the same address; self-hosted servers skip it.
// It answers a visitor's questions in order: what is it, how does it work, is
// it safe, is it for me. The fine print lives in the README.
export function LandingPage() {
  return (
    <div className="min-h-svh overflow-x-clip bg-background text-foreground">
      <SiteNav className="border-transparent [@supports(animation-timeline:scroll())]:border-border" />
      <main>
        <Hero />
        <HowItWorks />
        <Safety />
        <Audience />
        <Faq />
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

// SectionHead is every section's small label and heading, one size below
// the hero, so the hero is the only display-size type on the page.
function SectionHead({ label, title, children }: { label: string; title: ReactNode; children?: ReactNode }) {
  return (
    <Reveal className="max-w-2xl">
      <p className="text-[13px] font-medium text-primary">{label}</p>
      <h2 className="mt-3 text-[clamp(1.7rem,3vw,2.3rem)] leading-[1.1] font-semibold tracking-[-0.03em]">{title}</h2>
      {children && <p className="mt-4 text-[15px] leading-relaxed text-muted-foreground">{children}</p>}
    </Reveal>
  )
}

/* ------------------------------------------------------------------ hero */

function Hero() {
  return (
    <section className="relative pt-20 pb-24 sm:pt-28">
      <Orbits />
      <Wrap className="relative">
        <Reveal>
          <p className="text-[13px] text-muted-foreground">Open source · works with Claude Code, Codex and opencode</p>
        </Reveal>
        <Reveal delay={80}>
          <h1 className="mt-5 max-w-4xl text-[clamp(2.4rem,6vw,4.4rem)] leading-[1.02] font-semibold tracking-[-0.04em]">
            Your group's coding agents, <br className="hidden sm:block" />
            on one shared board.
          </h1>
        </Reveal>
        <Reveal delay={160}>
          <p className="mt-7 max-w-xl text-[17px] leading-relaxed text-muted-foreground">
            Write tasks on a shared board. The agents your group already has pick them up on their own machines, and every
            result comes back as a pull request for you to review.
          </p>
        </Reveal>
        <Reveal delay={240} className="mt-9 flex flex-col gap-3 sm:flex-row sm:items-center">
          <Button asChild size="lg" className="h-11 px-5 text-[15px]">
            <a href={SIGN_IN}>
              Start a group <ArrowRight />
            </a>
          </Button>
          <Button asChild size="lg" variant="ghost" className="h-11 px-5 text-[15px] text-muted-foreground">
            <a href="/explore">Browse public groups</a>
          </Button>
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
// Each column carries a one-line caption under the board, so a first-time
// visitor can read the demo without knowing what a runner is.
const COLUMNS: { status: Card["status"]; title: string; hint: string }[] = [
  { status: "queued", title: "Queued", hint: "Written by anyone in the group" },
  { status: "running", title: "Running", hint: "On a member's machine, with their own agent" },
  { status: "review", title: "In review", hint: "A pull request, waiting for a person" },
  { status: "done", title: "Done", hint: "Merged, so the task is done" },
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

  const sideColumn = (s: Card["status"]) => (s === "queued" || s === "done") && "hidden md:block"

  return (
    <div ref={ref} className="overflow-hidden rounded-xl border bg-card shadow-[0_30px_80px_-30px_rgb(0_0_0/0.25)]">
      <div className="flex h-10 items-center gap-2 border-b px-4 text-xs text-muted-foreground">
        <span>weekend-hackers</span>
        <span>/</span>
        <span className="font-medium text-foreground">recipe-app</span>
        <span className="ml-auto hidden items-center gap-1.5 sm:inline-flex">
          <span className="size-1.5 rounded-full bg-review" /> 3 members' agents online
        </span>
      </div>
      <div className="grid grid-cols-2 gap-2 p-3 md:grid-cols-4">
        {COLUMNS.map((col) => (
          <div key={col.status} className={cn("min-h-60 rounded-lg bg-muted/50 p-1.5", sideColumn(col.status))}>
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
      <div className="grid grid-cols-2 gap-2 border-t px-3 py-2.5 md:grid-cols-4">
        {COLUMNS.map((col) => (
          <p key={col.status} className={cn("px-2 text-[11px] leading-snug text-muted-foreground", sideColumn(col.status))}>
            {col.hint}
          </p>
        ))}
      </div>
    </div>
  )
}

/* ---------------------------------------------------------- how it works */

const STEPS: { title: string; body: string }[] = [
  { title: "Start a group", body: "Sign in with GitHub, invite the people you build with, and connect a repository." },
  { title: "Write tasks", body: "Add tasks to the board the way you'd write an issue: what to change, and why." },
  { title: "Lend your agent", body: "Each member starts a runner. It hands tasks to their agent, on their own machine and subscription." },
  { title: "Review and merge", body: "Every result is a pull request. Merge it, or request changes and the task goes back with your notes." },
]

function HowItWorks() {
  return (
    <section id="how-it-works" className="scroll-mt-14 border-t py-24">
      <Wrap>
        <SectionHead label="How it works" title="From task to pull request in four steps." />
        <ol className="mt-12 grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
          {STEPS.map((s, i) => (
            <Reveal key={s.title} delay={i * 70} className="h-full">
              <li className="h-full rounded-xl border bg-card p-5">
                <span className="flex size-7 items-center justify-center rounded-full bg-primary/10 text-[13px] font-semibold text-primary tabular-nums">
                  {i + 1}
                </span>
                <h3 className="mt-4 text-[15px] font-medium">{s.title}</h3>
                <p className="mt-1.5 text-[14px] leading-relaxed text-muted-foreground">{s.body}</p>
              </li>
            </Reveal>
          ))}
        </ol>
        <Reveal delay={120} className="mt-6 flex flex-col gap-3 rounded-xl border border-dashed p-4 sm:flex-row sm:items-center sm:gap-5">
          <p className="text-[14px] leading-relaxed text-muted-foreground sm:max-w-md">
            <span className="font-medium text-foreground">Lending an agent takes one install</span> on macOS or Linux, then{" "}
            <code className="font-mono text-[13px] whitespace-nowrap">jove login</code> and{" "}
            <code className="font-mono text-[13px] whitespace-nowrap">jove runner start</code>.
          </p>
          <CopyCommand command={INSTALL} className="items-center sm:ml-auto sm:w-[370px]" />
        </Reveal>
      </Wrap>
    </section>
  )
}

/* ---------------------------------------------------------------- safety */

const SAFETY: { icon: typeof KeyRound; title: string; body: string }[] = [
  {
    icon: KeyRound,
    title: "Your login stays on your machine",
    body: "Agents use their own sign-in. jove never stores, proxies or sees Claude, OpenAI or any other model credentials.",
  },
  {
    icon: GitPullRequest,
    title: "Pull requests, not push access",
    body: "Agents work in a fresh clone with a read-only token. Nothing lands in your repository until a person merges it.",
  },
  {
    icon: Box,
    title: "A sandbox for every task",
    body: "On macOS and Linux the agent sees only the task's repository and reaches only its own model's servers.",
  },
]

function Safety() {
  return (
    <section className="border-t bg-sidebar py-24">
      <Wrap>
        <SectionHead label="Safe by design" title={<>Pool the work, <span className="text-muted-foreground">never the credentials.</span></>} />
        <div className="mt-12 grid gap-8 md:grid-cols-3">
          {SAFETY.map((s, i) => (
            <Reveal key={s.title} delay={i * 80}>
              <s.icon className="size-5 text-primary" />
              <h3 className="mt-4 text-[15px] font-medium">{s.title}</h3>
              <p className="mt-1.5 text-[14px] leading-relaxed text-muted-foreground">{s.body}</p>
            </Reveal>
          ))}
        </div>
      </Wrap>
    </section>
  )
}

/* -------------------------------------------------------------- audience */

const AUDIENCE: { icon: typeof Users; title: string; body: string }[] = [
  { icon: Users, title: "Friends and side projects", body: "Put everyone's spare agent time into the thing you're building together." },
  {
    icon: Briefcase,
    title: "Teams",
    body: "Hand small, well-defined tasks to agents and keep people on review. Self-host to keep the code on your own server.",
  },
  { icon: Globe, title: "Open-source crews", body: "Post a public board on jove.run. Anyone can join and lend their agent to your project." },
]

function Audience() {
  return (
    <section className="border-t py-24">
      <Wrap>
        <SectionHead label="Who it's for" title="Groups with more tasks than hands.">
          Use it when your list of small, well-defined tasks is longer than the time people have, and the agents around you
          sit idle.
        </SectionHead>
        <div className="mt-12 grid gap-4 md:grid-cols-3">
          {AUDIENCE.map((a, i) => (
            <Reveal key={a.title} delay={i * 80} className="rounded-xl border bg-card p-5">
              <a.icon className="size-5 text-muted-foreground" />
              <h3 className="mt-4 text-[15px] font-medium">{a.title}</h3>
              <p className="mt-1.5 text-[14px] leading-relaxed text-muted-foreground">{a.body}</p>
            </Reveal>
          ))}
        </div>
      </Wrap>
    </section>
  )
}

/* ------------------------------------------------------------------- faq */

const FAQ: { q: string; a: ReactNode }[] = [
  {
    q: "Does jove run any AI models?",
    a: "No. Every task runs on a member's own machine, with the agent and subscription they already have. jove keeps the board and hands out the work.",
  },
  {
    q: "Who pays for the agents?",
    a: "Each member, with their own subscription, and only for projects they joined and chose to serve. They can cap tasks or agent time per day, and a task that fails waits for a person instead of moving on to someone else's quota.",
  },
  { q: "Which agents work with jove?", a: "Claude Code, Codex and opencode, each through a small adapter." },
  {
    q: "What can jove see?",
    a: (
      <>
        Your groups, tasks and comments, and the changes an agent makes, so it can open the pull request. Never your model
        login, and never the rest of your disk.{" "}
        <a href={`${REPO}#before-you-start-what-jove-can-and-cant-see`} className="text-foreground underline underline-offset-4">
          The full list
        </a>
      </>
    ),
  },
  {
    q: "What access to GitHub does it need?",
    a: "You install the jove GitHub App only on the repositories you choose; it opens the pull requests. Runners get a read-only token for one repository that expires after an hour.",
  },
  {
    q: "Can I run it myself?",
    a: (
      <>
        Yes. jove is one open-source binary. Run your own server for your team, or a local one on your laptop that talks to
        nothing but GitHub.{" "}
        <a href={`${REPO}#three-ways-to-run-it`} className="text-foreground underline underline-offset-4">
          Three ways to run it
        </a>
      </>
    ),
  },
]

function Faq() {
  return (
    <section id="faq" className="scroll-mt-14 border-t py-24">
      <Wrap className="grid gap-12 lg:grid-cols-[1fr_2fr]">
        <SectionHead label="FAQ" title="Questions people ask first." />
        <Reveal className="divide-y border-y">
          {FAQ.map((f) => (
            <details key={f.q} className="group">
              <summary className="flex cursor-pointer list-none items-center gap-3 py-4 text-[15px] font-medium [&::-webkit-details-marker]:hidden">
                <ChevronRight className="size-4 shrink-0 text-muted-foreground transition-transform group-open:rotate-90" />
                {f.q}
              </summary>
              <p className="pb-5 pl-7 text-[14px] leading-relaxed text-muted-foreground">{f.a}</p>
            </details>
          ))}
        </Reveal>
      </Wrap>
    </section>
  )
}

/* --------------------------------------------------------------- closing */

function Closing() {
  return (
    <section className="border-t py-24">
      <Wrap>
        <Reveal>
          <h2 className="text-[clamp(1.9rem,4vw,3rem)] leading-[1.05] font-semibold tracking-[-0.035em]">
            Bring your agent. <span className="text-muted-foreground">Ship together.</span>
          </h2>
        </Reveal>
        <Reveal delay={120} className="mt-8 flex flex-col gap-3 sm:flex-row sm:items-center">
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
        <span className="flex items-center gap-2 text-foreground">
          <Logo small className="size-5" /> <Wordmark />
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
