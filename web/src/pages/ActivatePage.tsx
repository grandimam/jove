import { useMutation, useQuery } from "@tanstack/react-query"
import { Check, Terminal, X } from "lucide-react"
import { useState } from "react"
import { useSearchParams } from "react-router"
import { Crumb, PageHeader } from "@/components/PageHeader"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { api } from "@/lib/api"
import { useMe } from "@/lib/queries"

// ActivatePage approves a `jove login` started in a terminal.
export function ActivatePage() {
  const [params, setParams] = useSearchParams()
  const [typed, setTyped] = useState(params.get("code") ?? "")
  const code = params.get("code") ?? ""
  const me = useMe()
  const info = useQuery({ queryKey: ["device", code], queryFn: () => api.deviceInfo(code), enabled: code !== "", retry: false })
  const decide = useMutation({ mutationFn: (approve: boolean) => api.deviceDecide(code, approve) })

  return (
    <>
      <PageHeader>
        <Crumb>Sign in a terminal</Crumb>
      </PageHeader>
      <div className="mx-auto w-full max-w-md p-6 pt-12">
        <div className="rounded-xl border bg-card shadow-xs p-6">
          <div className="mb-4 flex size-10 items-center justify-center rounded-full bg-muted">
            <Terminal className="size-5" />
          </div>
          {decide.isSuccess ? (
            <>
              <h1 className="text-[15px] font-semibold">{decide.variables ? "Signed in" : "Denied"}</h1>
              <p className="mt-1 text-muted-foreground">
                {decide.variables ? "You can close this tab and go back to your terminal." : "That terminal won't be signed in."}
              </p>
            </>
          ) : !code || info.error ? (
            <form
              onSubmit={(e) => {
                e.preventDefault()
                setParams({ code: typed.trim().toUpperCase() })
              }}
              className="grid gap-3"
            >
              <h1 className="text-[15px] font-semibold">Enter the code from your terminal</h1>
              {info.error && <p className="text-sm text-destructive">{info.error.message}</p>}
              <Input
                autoFocus
                placeholder="XXXX-XXXX"
                className="font-mono tracking-wider uppercase"
                value={typed}
                onChange={(e) => setTyped(e.target.value)}
                required
              />
              <Button type="submit">Continue</Button>
            </form>
          ) : (
            <>
              <h1 className="text-[15px] font-semibold">Sign in {info.data?.client ?? "a terminal"}?</h1>
              <p className="mt-1 text-muted-foreground">
                It will act as <span className="font-medium text-foreground">{me.data?.handle}</span>: add tasks, and run
                tasks with its owner's own agent. Only approve a code you just saw in your own terminal.
              </p>
              <div className="mt-2 font-mono text-lg tracking-widest">{code}</div>
              <div className="mt-5 flex gap-2">
                <Button onClick={() => decide.mutate(true)} disabled={decide.isPending || !info.data}>
                  <Check /> Approve
                </Button>
                <Button variant="outline" onClick={() => decide.mutate(false)} disabled={decide.isPending}>
                  <X /> Deny
                </Button>
              </div>
              {decide.error && <p className="mt-3 text-sm text-destructive">{decide.error.message}</p>}
            </>
          )}
        </div>
      </div>
    </>
  )
}
