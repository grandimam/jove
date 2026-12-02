import { useQueryClient } from "@tanstack/react-query"
import { ArrowRight, Check, Loader2 } from "lucide-react"
import { useEffect, useRef, useState, type ReactNode } from "react"
import { useLocation } from "react-router"
import { Logo } from "@/components/Logo"
import { ErrorState } from "@/components/states"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { api } from "@/lib/api"
import { keys, useAuthStatus } from "@/lib/queries"
import { cn } from "@/lib/utils"

// AuthGate shows the app to signed-in people. Signed-out visitors get the
// one-time setup page until a GitHub App is connected, and the sign-in page
// after that.
export function AuthGate({ children }: { children: ReactNode }) {
  const status = useAuthStatus()
  const { pathname } = useLocation()
  if (status.isPending) {
    return (
      <div className="flex min-h-svh items-center justify-center">
        <Loader2 className="size-5 animate-spin text-muted-foreground" />
      </div>
    )
  }
  if (status.error) {
    return (
      <div className="mx-auto max-w-md p-6 pt-24">
        <ErrorState error={status.error} onRetry={() => status.refetch()} />
      </div>
    )
  }
  const s = status.data
  if (s.dev || s.signed_in) return <>{children}</>
  if (pathname === "/" || pathname === "/setup" || pathname.startsWith("/activate")) {
    return s.configured ? <SignInPage /> : <SetupPage />
  }
  // Signed-out visitors may browse public groups, people and Explore; the
  // pages themselves show "not found" for anything private. Invite links
  // (/invite/<code>) render the same way: the invite, with a sign-in that
  // comes back to it.
  return <>{children}</>
}

function Shell({ children }: { children: ReactNode }) {
  return (
    <div className="flex min-h-svh flex-col items-center justify-center bg-sidebar px-4 py-12">
      <div className="w-full max-w-[360px]">
        <Logo className="mx-auto size-11" />
        {children}
      </div>
    </div>
  )
}

function SignInPage() {
  const { pathname, search } = useLocation()
  const params = new URLSearchParams(search)
  const justSetUp = params.get("setup") === "done"
  params.delete("setup")
  const back = pathname + (params.size ? `?${params}` : "")
  return (
    <Shell>
      <h1 className="mt-6 text-center text-lg font-semibold tracking-tight">Sign in to jove</h1>
      <p className="mt-1 text-center text-muted-foreground">
        {justSetUp ? "GitHub is connected. Sign in to start your first group." : "Your coding agents, on your machine."}
      </p>
      <Button asChild className="mt-6 h-10 w-full">
        <a href={`/auth/github/login?return_to=${encodeURIComponent(back)}`}>
          <GitHubMark /> Continue with GitHub
        </a>
      </Button>
      <p className="mt-6 text-center text-xs leading-relaxed text-muted-foreground">
        jove reads your GitHub profile to sign you in. It only works on a repository once its owner installs the jove
        app on it.
      </p>
    </Shell>
  )
}

// SetupPage connects a GitHub App: prove you run this server with the setup
// code from its log, name the app, and GitHub creates it in one click. The
// desktop app, which started the server, opens /setup?code=… with the code,
// so the first step is done for you.
function SetupPage() {
  const qc = useQueryClient()
  const { search } = useLocation()
  const given = new URLSearchParams(search).get("code") ?? ""
  const [code, setCode] = useState(given)
  const [verified, setVerified] = useState(false)
  // App names are unique across all of GitHub, and every jove runs on
  // localhost, so the suggestion gets a random suffix: "jove-k3x9qa".
  const [name, setName] = useState(defaultAppName)
  const [owner, setOwner] = useState<"me" | "org">("me")
  const [org, setOrg] = useState("")
  const [error, setError] = useState("")
  const [busy, setBusy] = useState(false)

  async function check(c: string) {
    setBusy(true)
    setError("")
    try {
      await api.setupVerify(c)
      setVerified(true)
    } catch (err) {
      setError((err as Error).message)
    } finally {
      setBusy(false)
    }
  }

  function verify(e: React.FormEvent) {
    e.preventDefault()
    void check(code)
  }

  // A code that came with the page is checked straight away, once.
  const checkedGiven = useRef(false)
  useEffect(() => {
    if (!given || checkedGiven.current) return
    checkedGiven.current = true
    void check(given)
  }, [given])

  async function create(e: React.FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError("")
    try {
      const m = await api.setupManifest(name.trim(), owner === "org" ? org.trim() : "")
      // GitHub's manifest flow is a form post from the browser.
      const form = document.createElement("form")
      form.method = "post"
      form.action = m.action
      const field = document.createElement("input")
      field.type = "hidden"
      field.name = "manifest"
      field.value = m.manifest
      form.append(field)
      document.body.append(form)
      form.submit()
    } catch (err) {
      setError((err as Error).message)
      setBusy(false)
      qc.invalidateQueries({ queryKey: keys.auth })
    }
  }

  return (
    <Shell>
      <h1 className="mt-6 text-center text-lg font-semibold tracking-tight">Set up jove</h1>
      <p className="mt-1 text-center text-muted-foreground">Connect a GitHub App so people can sign in. This happens once.</p>

      <ol className="mt-6 grid gap-5">
        <Step n={1} done={verified} title="Enter the setup code">
          {!verified && (
            <form onSubmit={verify} className="grid gap-2">
              <p className="text-xs text-muted-foreground">
                The server printed it in its log when it started. It proves you run this server.
              </p>
              <Input
                autoFocus
                placeholder="XXXX-XXXX-XXXX"
                className="bg-background font-mono tracking-wider uppercase"
                value={code}
                onChange={(e) => setCode(e.target.value)}
                required
              />
              <Button type="submit" disabled={busy}>
                Continue
              </Button>
            </form>
          )}
        </Step>

        <Step n={2} done={false} title="Create the GitHub App" muted={!verified}>
          {verified && (
            <form onSubmit={create} className="grid gap-3">
              <div className="grid gap-1.5">
                <Label htmlFor="app-name" className="text-xs">
                  App name
                </Label>
                <Input id="app-name" className="bg-background" value={name} maxLength={34} onChange={(e) => setName(e.target.value)} required />
                <span className="text-xs text-muted-foreground">Unique across GitHub. People see it when they sign in.</span>
              </div>
              <div className="grid gap-1.5">
                <span className="text-xs font-medium">Owned by</span>
                <div className="grid grid-cols-2 gap-2">
                  {(["me", "org"] as const).map((o) => (
                    <button
                      key={o}
                      type="button"
                      onClick={() => setOwner(o)}
                      className={cn(
                        "rounded-md border bg-background px-3 py-2 text-left text-xs",
                        owner === o && "border-primary ring-2 ring-primary/20",
                      )}
                    >
                      {o === "me" ? "My GitHub account" : "An organization"}
                    </button>
                  ))}
                </div>
                {owner === "org" && (
                  <Input placeholder="organization" className="bg-background" value={org} onChange={(e) => setOrg(e.target.value)} required />
                )}
              </div>
              <Button type="submit" disabled={busy}>
                Create on GitHub <ArrowRight />
              </Button>
              <span className="text-xs text-muted-foreground">
                GitHub shows the app's permissions; press Create there and you'll come straight back.
              </span>
            </form>
          )}
        </Step>
      </ol>
      {error && <p className="mt-4 text-center text-sm text-destructive">{error}</p>}
    </Shell>
  )
}

function defaultAppName(): string {
  const alphabet = "abcdefghijklmnopqrstuvwxyz0123456789"
  const bytes = crypto.getRandomValues(new Uint8Array(6))
  return "jove-" + Array.from(bytes, (b) => alphabet[b % alphabet.length]).join("")
}

function Step({ n, done, title, muted, children }: { n: number; done: boolean; title: string; muted?: boolean; children?: ReactNode }) {
  return (
    <li className={cn("grid grid-cols-[28px_1fr] gap-3", muted && "opacity-50")}>
      <span
        className={cn(
          "flex size-7 items-center justify-center rounded-full border bg-background text-xs font-medium",
          done && "border-done bg-done text-white",
        )}
      >
        {done ? <Check className="size-3.5" /> : n}
      </span>
      <div className="grid gap-2 pt-1">
        <span className="text-[13px] font-medium">{title}</span>
        {children}
      </div>
    </li>
  )
}

export function GitHubMark({ className = "size-4" }: { className?: string }) {
  return (
    <svg viewBox="0 0 16 16" className={className} aria-hidden="true" fill="currentColor">
      <path d="M8 0C3.58 0 0 3.58 0 8c0 3.54 2.29 6.53 5.47 7.59.4.07.55-.17.55-.38 0-.19-.01-.82-.01-1.49-2.01.37-2.53-.49-2.69-.94-.09-.23-.48-.94-.82-1.13-.28-.15-.68-.52-.01-.53.63-.01 1.08.58 1.23.82.72 1.21 1.87.87 2.33.66.07-.52.28-.87.51-1.07-1.78-.2-3.64-.89-3.64-3.95 0-.87.31-1.59.82-2.15-.08-.2-.36-1.02.08-2.12 0 0 .67-.21 2.2.82.64-.18 1.32-.27 2-.27.68 0 1.36.09 2 .27 1.53-1.04 2.2-.82 2.2-.82.44 1.1.16 1.92.08 2.12.51.56.82 1.27.82 2.15 0 3.07-1.87 3.75-3.65 3.95.29.25.54.73.54 1.48 0 1.07-.01 1.93-.01 2.2 0 .21.15.46.55.38A8.013 8.013 0 0016 8c0-4.42-3.58-8-8-8z" />
    </svg>
  )
}
