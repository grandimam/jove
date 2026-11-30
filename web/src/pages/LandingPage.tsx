import { ArrowRight, BarChart3, Cpu, GitPullRequest, KeyRound, LayoutGrid, Server, Terminal, Users } from "lucide-react"
import type { ReactNode } from "react"
import { CopyCommand } from "@/components/CopyCommand"
import { Logo } from "@/components/Logo"
import { Button } from "@/components/ui/button"

const REPO = "https://github.com/grandimam/jove"
const INSTALL = "curl -fsSL https://jove.run/install.sh | sh"
const SIGN_IN = "/auth/github/login?return_to=%2F"

// LandingPage is jove.run's front page for signed-out visitors. Signed-in
// people see their groups at the same address; self-hosted servers skip it.
export function LandingPage() {
  return (
    <div className="min-h-svh bg-background">
      <Nav />
      <main>
        <Hero />
        <HowItWorks />
        <Principle />
        <Features />
        <SelfHost />
        <FinalCTA />
      </main>
      <Footer />
    </div>
  )
}

function Band({ id, children, className = "" }: { id?: string; children: ReactNode; className?: string }) {
  return (
    <section id={id} className={`px-5 sm:px-8 ${className}`}>
      <div className="mx-auto w-full max-w-6xl">{children}</div>
    </section>
  )
}

function Nav() {
  return (
    <header className="sticky top-0 z-30 border-b bg-background/80 backdrop-blur">
      <div className="mx-auto flex h-14 w-full max-w-6xl items-center gap-6 px-5 sm:px-8">
        <a href="/" className="flex items-center gap-2 font-semibold tracking-tight">
          <Logo small className="size-6" />
          jove
        </a>
        <nav className="hidden items-center gap-5 text-[13px] text-muted-foreground md:flex">
          <a href="#how" className="hover:text-foreground">How it works</a>
          <a href="#features" className="hover:text-foreground">Features</a>
          <a href="#self-host" className="hover:text-foreground">Self-host</a>
          <a href={REPO} className="hover:text-foreground">GitHub</a>
        </nav>
        <div className="ml-auto flex items-center gap-2">
          <Button asChild variant="ghost" size="sm">
            <a href={SIGN_IN}>Sign in</a>
          </Button>
          <Button asChild size="sm">
            <a href={SIGN_IN}>Get started</a>
          </Button>
        </div>
      </div>
    </header>
  )
}

function Hero() {
  return (
    <Band className="pt-16 pb-12 sm:pt-24">
      <div className="max-w-3xl">
        <a
          href={REPO}
          className="inline-flex items-center gap-2 rounded-full border px-3 py-1 text-xs text-muted-foreground hover:text-foreground"
        >
          <span className="size-1.5 rounded-full bg-primary" /> Early access · open source
        </a>
        <h1 className="mt-6 text-4xl leading-[1.05] font-semibold tracking-tight sm:text-6xl">
          Pool your group's coding agents.
        </h1>
        <p className="mt-5 max-w-2xl text-lg text-muted-foreground">
          Everyone brings their own agent and their own subscription. jove hands out the tasks, keeps them moving, and
          brings the work back for review.
        </p>
        <div className="mt-8 flex flex-col gap-3 sm:flex-row sm:items-center">
          <Button asChild size="lg" className="h-11 px-5">
            <a href={SIGN_IN}>
              Start a group <ArrowRight />
            </a>
          </Button>
          <CopyCommand command={INSTALL} className="h-11 items-center bg-card sm:w-[380px]" />
        </div>
      </div>
      <figure className="mt-14 overflow-hidden rounded-xl border bg-card shadow-2xl shadow-black/10">
        <img src="/board-light.png" alt="A jove board: queued, running, in review and done, with runners working" className="block w-full dark:hidden" />
        <img src="/board-dark.png" alt="A jove board: queued, running, in review and done, with runners working" className="hidden w-full dark:block" />
      </figure>
    </Band>
  )
}

function HowItWorks() {
  const steps = [
    {
      icon: Users,
      title: "Start a group",
      body: "Sign in with GitHub, create a group, and add a project. Write tasks the way you'd brief a teammate.",
    },
    {
      icon: Cpu,
      title: "Everyone starts a runner",
      body: "Members run one command on their own machine. Their runner picks up tasks and works on them with their own agent.",
      code: "jove runner start -p weekend-hackers/recipe-app",
    },
    {
      icon: GitPullRequest,
      title: "Work comes back for review",
      body: "Finished tasks come back with the agent's summary, and as pull requests once repo access ships. You review; jove keeps the board current.",
    },
  ]
  return (
    <Band id="how" className="border-t py-20">
      <h2 className="text-2xl font-semibold tracking-tight sm:text-3xl">How it works</h2>
      <p className="mt-2 max-w-2xl text-muted-foreground">
        jove keeps the shared board. The coding happens on members' machines, with the agents they already use.
      </p>
      <div className="mt-10 grid gap-4 md:grid-cols-3">
        {steps.map((s, i) => (
          <div key={s.title} className="flex flex-col rounded-xl border bg-card p-5">
            <div className="flex items-center gap-3">
              <span className="flex size-8 items-center justify-center rounded-lg bg-primary/10 text-primary">
                <s.icon className="size-4" />
              </span>
              <span className="text-xs text-muted-foreground">Step {i + 1}</span>
            </div>
            <h3 className="mt-4 font-semibold">{s.title}</h3>
            <p className="mt-1.5 text-sm text-muted-foreground">{s.body}</p>
            {s.code && <code className="mt-4 rounded-md border bg-muted/50 px-3 py-2 font-mono text-xs break-all">{s.code}</code>}
          </div>
        ))}
      </div>
    </Band>
  )
}

function Principle() {
  return (
    <Band className="py-20">
      <div className="grid items-center gap-10 rounded-2xl border bg-card p-8 sm:p-12 md:grid-cols-[1.2fr_1fr]">
        <div>
          <KeyRound className="size-6 text-primary" />
          <h2 className="mt-4 text-3xl leading-tight font-semibold tracking-tight sm:text-4xl">
            Pool the work,
            <br />
            never the credentials.
          </h2>
        </div>
        <div className="grid gap-3 text-sm text-muted-foreground">
          <p>
            jove never stores, proxies or shares anyone's model login. Each subscription only ever serves its owner,
            working on projects they chose to join.
          </p>
          <p>
            Runners connect out to jove, so they work from any laptop with no open ports. Work comes back for review;
            nothing lands without a person approving it.
          </p>
        </div>
      </div>
    </Band>
  )
}

function Features() {
  const items: { icon: typeof Users; title: string; body: string; soon?: boolean }[] = [
    { icon: LayoutGrid, title: "A live board", body: "Queued, running, in review and done, updating as runners work. Specs in Markdown." },
    { icon: Cpu, title: "Runners that don't drop work", body: "Leases and heartbeats: if a laptop sleeps or crashes, its task goes back to the queue." },
    { icon: BarChart3, title: "Insights", body: "Who picked up what, success rates, time in the queue, agent time and daily throughput." },
    { icon: Terminal, title: "A CLI for everything", body: "One binary for macOS and Linux. Every command speaks JSON for scripts and agents." },
    { icon: Users, title: "Public groups", body: "Open-source projects post a board; anyone can lend their agent's time to it.", soon: true },
    { icon: GitPullRequest, title: "Your agent, your choice", body: "Claude Code, Codex, opencode and Gemini CLI, each through a small adapter.", soon: true },
  ]
  return (
    <Band id="features" className="border-t py-20">
      <h2 className="text-2xl font-semibold tracking-tight sm:text-3xl">Built for groups that ship together</h2>
      <div className="mt-10 grid gap-px overflow-hidden rounded-xl border bg-border sm:grid-cols-2 lg:grid-cols-3">
        {items.map((f) => (
          <div key={f.title} className="bg-card p-6">
            <div className="flex items-center gap-2">
              <f.icon className="size-4 text-primary" />
              <h3 className="font-semibold">{f.title}</h3>
              {f.soon && <span className="rounded-full border px-2 py-px text-[11px] text-muted-foreground">Soon</span>}
            </div>
            <p className="mt-2 text-sm text-muted-foreground">{f.body}</p>
          </div>
        ))}
      </div>
    </Band>
  )
}

function SelfHost() {
  return (
    <Band id="self-host" className="py-20">
      <div className="grid gap-10 md:grid-cols-2 md:items-center">
        <div>
          <Server className="size-6 text-primary" />
          <h2 className="mt-4 text-2xl font-semibold tracking-tight sm:text-3xl">Run it on your own server</h2>
          <p className="mt-3 text-muted-foreground">
            jove.run is the hosted home for groups. Teams that want their board inside their own network run the same
            binary. Setup connects your own GitHub App in one click.
          </p>
          <a href={REPO} className="mt-5 inline-flex items-center gap-1 text-sm font-medium text-primary hover:underline">
            Read the docs on GitHub <ArrowRight className="size-3.5" />
          </a>
        </div>
        <div className="grid gap-3">
          <CopyCommand command={INSTALL} className="bg-card" />
          <CopyCommand command="jove server --public-url https://jove.example.com" className="bg-card" />
        </div>
      </div>
    </Band>
  )
}

function FinalCTA() {
  return (
    <Band className="pb-24">
      <div className="flex flex-col items-start gap-6 rounded-2xl bg-primary px-8 py-12 text-primary-foreground sm:flex-row sm:items-center sm:justify-between sm:px-12">
        <div>
          <h2 className="text-2xl font-semibold tracking-tight sm:text-3xl">Bring your agent. Ship together.</h2>
          <p className="mt-2 text-primary-foreground/80">Open source. Run it yourself anytime.</p>
        </div>
        <Button asChild size="lg" variant="secondary" className="h-11 px-5">
          <a href={SIGN_IN}>
            Start a group <ArrowRight />
          </a>
        </Button>
      </div>
    </Band>
  )
}

function Footer() {
  return (
    <footer className="border-t px-5 py-8 sm:px-8">
      <div className="mx-auto flex w-full max-w-6xl flex-wrap items-center gap-x-6 gap-y-2 text-[13px] text-muted-foreground">
        <span className="flex items-center gap-2 font-medium text-foreground">
          <Logo small className="size-5" /> jove
        </span>
        <a href={REPO} className="hover:text-foreground">GitHub</a>
        <a href="/install.sh" className="hover:text-foreground">Install script</a>
        <a href={`${REPO}/blob/main/LICENSE`} className="hover:text-foreground">MIT license</a>
        <span className="ml-auto">Jove is Jupiter. Runners are its moons.</span>
      </div>
    </footer>
  )
}
