import { useQueryClient } from "@tanstack/react-query"
import { Loader2 } from "lucide-react"
import { useState, type ReactNode } from "react"
import { Logo } from "@/components/Logo"
import { ErrorState } from "@/components/states"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { accessToken, isAccessDenied } from "@/lib/api"
import { useMe } from "@/lib/queries"

// AccessGate shows its children once the server accepts us, and asks for the
// server's access token when it doesn't.
export function AccessGate({ children }: { children: ReactNode }) {
  const me = useMe()
  if (me.isPending) {
    return (
      <div className="flex min-h-svh items-center justify-center">
        <Loader2 className="size-5 animate-spin text-muted-foreground" />
      </div>
    )
  }
  if (isAccessDenied(me.error)) return <TokenForm />
  if (me.error) {
    return (
      <div className="mx-auto max-w-md p-6 pt-24">
        <ErrorState error={me.error} onRetry={() => me.refetch()} />
      </div>
    )
  }
  return <>{children}</>
}

function TokenForm() {
  const qc = useQueryClient()
  const [value, setValue] = useState("")
  const hadToken = accessToken.get() !== null
  return (
    <div className="flex min-h-svh flex-col items-center justify-center bg-sidebar px-4">
      <div className="w-full max-w-[340px]">
        <Logo className="mx-auto size-10" />
        <h1 className="mt-6 text-center text-lg font-semibold tracking-tight">Welcome to jove</h1>
        <p className="mt-1 text-center text-muted-foreground">
          {hadToken ? "That access token didn't work. Check it and try again." : "This server is private. Paste its access token to continue."}
        </p>
        <form
          className="mt-6 grid gap-2"
          onSubmit={(e) => {
            e.preventDefault()
            accessToken.set(value.trim())
            qc.resetQueries()
          }}
        >
          <Input
            type="password"
            autoFocus
            autoComplete="off"
            placeholder="Access token"
            className="h-9 bg-background"
            value={value}
            onChange={(e) => setValue(e.target.value)}
            required
          />
          <Button type="submit" className="h-9">
            Continue
          </Button>
        </form>
        <p className="mt-6 text-center text-xs text-muted-foreground">Sign in with GitHub replaces this token soon.</p>
      </div>
    </div>
  )
}
