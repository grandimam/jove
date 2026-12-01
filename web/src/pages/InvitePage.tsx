import { ArrowRight, Globe, Lock, Unlink } from "lucide-react"
import { Link, useNavigate, useParams } from "react-router"
import { toast } from "sonner"
import { GitHubMark } from "@/components/AuthGate"
import { GroupMark, PersonAvatar } from "@/components/icons"
import { usePublicMode } from "@/components/mode"
import { Crumb, PageHeader } from "@/components/PageHeader"
import { Button } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { aRole, expiresIn, outranks, roleInfo, useAcceptInvite, useInvitePreview } from "@/lib/members"
import type { InvitePreview } from "@/lib/types"

// InvitePage is jove.run/invite/<code>: which group, what role, and who
// asked. Signed-out visitors see it too, with a sign-in that comes back here.
export function InvitePage() {
  const { code = "" } = useParams()
  const preview = useInvitePreview(code)
  return (
    <>
      <PageHeader>
        <Crumb>Invite</Crumb>
      </PageHeader>
      <div className="mx-auto w-full max-w-md p-6 pt-12">
        {preview.isPending ? (
          <Skeleton className="h-80 rounded-lg" />
        ) : preview.error ? (
          <div className="rounded-xl border bg-card shadow-xs p-6">
            <div className="mb-4 flex size-10 items-center justify-center rounded-full bg-muted">
              <Unlink className="size-5 text-muted-foreground" />
            </div>
            <h1 className="text-[15px] font-semibold">This invite can't be used</h1>
            <p className="mt-1 text-muted-foreground">{sentence(preview.error.message)}</p>
            <Button asChild variant="outline" size="sm" className="mt-5">
              <Link to="/explore">Explore public groups</Link>
            </Button>
          </div>
        ) : (
          <InviteCard code={code} invite={preview.data} />
        )}
      </div>
    </>
  )
}

// sentence capitalizes a server message and ends it with a full stop.
function sentence(msg: string) {
  const s = msg.charAt(0).toUpperCase() + msg.slice(1)
  return /[.!?]$/.test(s) ? s : `${s}.`
}

function InviteCard({ code, invite: p }: { code: string; invite: InvitePreview }) {
  const publicMode = usePublicMode()
  const accept = useAcceptInvite(code)
  const navigate = useNavigate()
  const name = p.display_name || p.group
  const inviter = p.invited_by.display_name || p.invited_by.handle
  const current = p.current_role
  const already = current && !outranks(p.role, current)

  return (
    <div className="rounded-xl border bg-card shadow-xs">
      <div className="p-6">
        <GroupMark handle={p.group} className="size-10 rounded-lg text-base" />
        <h1 className="mt-4 text-[15px] font-semibold">{name}</h1>
        <div className="mt-0.5 flex items-center gap-1.5 text-xs text-muted-foreground">
          <span>{p.group}</span>
          <span aria-hidden="true">·</span>
          <span className="inline-flex items-center gap-1 capitalize">
            {p.visibility === "public" ? <Globe className="size-3" /> : <Lock className="size-3" />}
            {p.visibility}
          </span>
          <span aria-hidden="true">·</span>
          <span>
            {p.members} member{p.members === 1 ? "" : "s"}
          </span>
        </div>
        {p.description && <p className="mt-3 text-muted-foreground">{p.description}</p>}

        <div className="mt-5 flex items-start gap-3 rounded-md bg-muted/60 p-3">
          <PersonAvatar person={p.invited_by} className="size-7" />
          <div className="min-w-0">
            <p>
              <span className="font-medium">{inviter}</span> invited you to join as{" "}
              <span className="font-medium">{aRole(p.role)}</span>.
            </p>
            <p className="mt-0.5 text-xs text-muted-foreground">You'll {roleInfo[p.role].you}.</p>
          </div>
        </div>

        {p.people.length > 0 && (
          <div className="mt-4 flex items-center gap-2">
            <div className="flex -space-x-1.5">
              {p.people.map((m) => (
                <PersonAvatar key={m.handle} person={m} className="size-5 text-[9px] ring-2 ring-card" />
              ))}
            </div>
            <span className="truncate text-xs text-muted-foreground">
              {p.people
                .slice(0, 2)
                .map((m) => m.handle)
                .join(", ")}
              {p.members > Math.min(2, p.people.length) && ` and ${p.members - Math.min(2, p.people.length)} more`}
            </span>
          </div>
        )}
      </div>

      <div className="grid gap-2 border-t px-6 py-4">
        {publicMode ? (
          <Button asChild className="w-full">
            <a href={`/auth/github/login?return_to=${encodeURIComponent(`/invite/${code}`)}`}>
              <GitHubMark /> Sign in with GitHub to accept
            </a>
          </Button>
        ) : already ? (
          <>
            <p className="text-muted-foreground">
              You're already {aRole(current)} of {name}.
            </p>
            <Button asChild variant="outline" className="w-full">
              <Link to={`/${p.group}`}>
                Open {name} <ArrowRight />
              </Link>
            </Button>
          </>
        ) : (
          <>
            {current && (
              <p className="text-muted-foreground">
                You're {aRole(current)} now; accepting makes you {aRole(p.role)}.
              </p>
            )}
            <Button
              className="w-full"
              disabled={accept.isPending}
              onClick={() =>
                accept.mutate(undefined, {
                  onSuccess: (g) => {
                    toast.success(`Welcome to ${g.display_name || g.handle}`, { description: `You're ${aRole(p.role)}.` })
                    navigate(`/${g.handle}`)
                  },
                })
              }
            >
              {accept.isPending ? "Joining…" : `Join ${name}`}
            </Button>
          </>
        )}
        {accept.error && <p className="text-sm text-destructive">{accept.error.message}</p>}
        <p className="text-center text-xs text-muted-foreground">This link expires {expiresIn(p.expires_at)}.</p>
      </div>
    </div>
  )
}
