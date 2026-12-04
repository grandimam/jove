import { GitPullRequest, Laptop, Terminal } from "lucide-react"
import { CopyCommand } from "@/components/CopyCommand"
import { Logo, Wordmark } from "@/components/Logo"
import { Button } from "@/components/ui/button"
import board from "../../../docs/assets/board-light.png"

const REPO = "https://github.com/grandimam/jove"
const INSTALL = "curl -fsSL https://tools.grandimam.net/jove/install.sh | sh"
// The site is served under /jove/ (vite.config.ts), so home is that, not /.
const HOME = import.meta.env.BASE_URL
const column = "mx-auto w-full max-w-6xl px-5 sm:px-8"
const link = "underline underline-offset-4 decoration-border hover:decoration-current"

export function LocalLandingPage() {
  return (
    <div className="min-h-svh bg-background text-foreground">
      <a href="#main" className="sr-only focus:not-sr-only focus:absolute focus:z-50 focus:bg-background focus:p-4">Skip to content</a>
      <header className="border-b">
        <div className={`${column} flex h-20 items-center justify-between gap-5`}>
          <a href={HOME} aria-label="Jove home" className="flex items-center gap-2 text-xl"><Logo className="size-8" /><Wordmark /></a>
          <nav aria-label="Main navigation" className="flex items-center gap-5 text-sm">
            <a href={REPO} className="text-muted-foreground hover:text-foreground">GitHub</a>
            <Button asChild><a href="#install">Install Jove</a></Button>
          </nav>
        </div>
      </header>
      <main id="main">
        <section className={`${column} pt-20 pb-14 sm:pt-28 sm:pb-20`}>
          <p className="text-sm font-medium tracking-wide text-primary">Open source · macOS &amp; Linux</p>
          <h1 className="mt-6 max-w-4xl text-[clamp(2.75rem,7vw,5.5rem)] leading-[1.04] font-semibold tracking-[-0.045em]">Your coding agents.<br /><span className="text-muted-foreground">Your machine.</span></h1>
          <p className="mt-7 max-w-xl text-lg leading-relaxed text-muted-foreground">A local task board for Claude Code, Codex and opencode. Queue work, run agents on your computer, and review each change.</p>
          <div className="mt-8 flex flex-wrap items-center gap-4">
            <Button asChild size="lg" className="h-12 px-6 text-base"><a href="#install">Get started locally</a></Button>
            <a href={`${REPO}#local-and-standalone`} className={`${link} text-sm`}>Read the setup guide</a>
          </div>
          <div className="mt-9 max-w-xl"><CopyCommand command={INSTALL} wrap className="py-3 [&_pre]:text-sm" /></div>
          <p className="mt-3 text-sm text-muted-foreground">One binary. Your existing agent subscription. MIT licensed.</p>
          <figure className="mt-16">
            <div className="overflow-hidden rounded-xl border bg-card shadow-xl shadow-black/5"><img src={board} width="2560" height="1440" alt="An example Jove board with tasks queued, running, in review and done." className="block h-auto w-full" fetchPriority="high" /></div>
            <figcaption className="mt-4 text-sm text-muted-foreground">An example board. Your own board runs on localhost.</figcaption>
          </figure>
        </section>

        <section className="border-y bg-sidebar py-14 sm:py-20" aria-label="How local Jove works">
          <div className={`${column} grid gap-10 md:grid-cols-3`}>
            {[
              { icon: Laptop, title: "Keep the board with you", text: "Your local server stores tasks, comments and diffs in SQLite on your machine." },
              { icon: Terminal, title: "Use the agents you have", text: "A runner hands tasks to your installed coding agent, using its existing login and subscription. Run several to work on more tasks at once." },
              { icon: GitPullRequest, title: "Review the result", text: "Connect a GitHub repository to receive changes as pull requests. You decide what gets merged." },
            ].map(({ icon: Icon, title, text }) => <div key={title}><Icon className="size-6 text-primary" /><h2 className="mt-5 text-lg font-medium">{title}</h2><p className="mt-3 text-base leading-relaxed text-muted-foreground">{text}</p></div>)}
          </div>
        </section>

        <section id="install" className={`${column} scroll-mt-6 py-20 sm:py-28`}>
          <div className="grid grid-cols-1 gap-12 lg:grid-cols-[0.8fr_1.2fr] lg:gap-20">
            <div>
              <p className="text-sm font-medium text-primary">Installation</p>
              <h2 className="mt-4 text-4xl leading-tight font-semibold tracking-tight">Start on localhost.</h2>
              <p className="mt-5 text-base leading-relaxed text-muted-foreground">You’ll need macOS or Linux, plus Claude Code, Codex or opencode installed and signed in to run tasks.</p>
              <p className="mt-4 text-base leading-relaxed text-muted-foreground">The current release connects to GitHub for repository access and pull requests. Agent requests still go to your chosen model provider.</p>
              <a className={`${link} mt-6 inline-block text-sm`} href={`${REPO}/releases/latest`}>View releases and downloads</a>
            </div>
            <ol className="space-y-9">
              <li><h3 className="text-lg font-medium">On a Mac, get the app</h3><p className="mt-2 mb-4 text-base leading-relaxed text-muted-foreground">It runs everything: the local server, the board, and your runners from the menu bar. The first time it opens, it walks you through creating your own GitHub App and signing in. Then connect a project to your repository and add runners, as many as you like.</p><Button asChild><a href={`${REPO}/releases/latest`}>Download for Mac</a></Button><p className="mt-4 text-sm leading-relaxed text-muted-foreground">It isn’t notarized yet: the first time, allow it in System Settings → Privacy &amp; Security → Open Anyway.</p></li>
              <li><h3 className="text-lg font-medium">Or use the terminal</h3><p className="mt-2 mb-4 text-base leading-relaxed text-muted-foreground">On Linux, or if you prefer a terminal. The installer downloads the release for your machine and verifies its checksum. Then start the local server in a folder where you want to keep Jove’s database, and leave it running.</p><CopyCommand command={INSTALL + "\njove server"} className="py-3 [&_pre]:text-sm" /><p className="mt-4 text-base leading-relaxed text-muted-foreground">Open <a className={link} href="http://localhost:7070">localhost:7070</a>, enter the setup code from your terminal, and create your own GitHub App. Then create a group and connect a project to your repository.</p></li>
              <li><h3 className="text-lg font-medium">Start your runners</h3><p className="mt-2 mb-4 text-base leading-relaxed text-muted-foreground">In another terminal, sign in and start a runner. Replace <code className="text-sm">you/your-repo</code> with your group and project, then add a task on the board. Each runner works on one task at a time; start more, each with its own name, to work on several at once.</p><CopyCommand command={"jove login\njove runner start -p you/your-repo --agent codex\njove runner start -p you/your-repo --agent claude --name second"} className="py-3 [&_pre]:text-sm" /></li>
            </ol>
          </div>
        </section>

        <section className="border-t py-16 sm:py-20">
          <div className={`${column} grid grid-cols-1 gap-8 md:grid-cols-[0.8fr_1.2fr] md:gap-20`}>
            <h2 className="text-2xl font-semibold tracking-tight">A few things to know.</h2>
            <div className="divide-y">
              {[
                { q: "Can I try the board without GitHub?", a: <>Run <code className="text-sm">jove server --dev</code> for a local board preview. This mode cannot run repository tasks.</> },
                { q: "Does it work entirely offline?", a: "The board lives locally. Running tasks still needs your coding agent’s provider, and the current repository workflow uses GitHub." },
                { q: "Can I run more than one agent at once?", a: "Yes. Each runner works on one task at a time, so add more runners to a project, with the same agent or different ones, and they work through its queue in parallel." },
                { q: "What happens after I merge a pull request?", a: "Your local server checks your open pull requests on GitHub every minute, so a merged one moves its task to done within a minute. GitHub can’t send webhooks to localhost, which is why it asks." },
                { q: "How do I update?", a: <>Run <code className="text-sm">jove update</code> for the CLI. For the Mac app, download the new version from the <a className={link} href={`${REPO}/releases/latest`}>latest release</a>.</> },
              ].map(({ q, a }) => <details key={q} className="py-5 first:pt-0"><summary className="cursor-pointer text-base font-medium">{q}</summary><p className="mt-3 text-base leading-relaxed text-muted-foreground">{a}</p></details>)}
            </div>
          </div>
        </section>
      </main>
      <footer className="border-t py-8"><div className={`${column} flex flex-wrap items-center justify-between gap-5 text-sm text-muted-foreground`}><a href={HOME} className="flex items-center gap-2 text-foreground"><Logo small className="size-5" /><Wordmark /></a><span>Made by <a href="https://x.com/thegrandimam" className="text-foreground hover:underline">grandimam</a></span><a className="hover:text-foreground" href={REPO}>Source on GitHub</a></div></footer>
    </div>
  )
}
