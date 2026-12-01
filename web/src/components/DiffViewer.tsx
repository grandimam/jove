import { ChevronRight, ExternalLink } from "lucide-react"
import { memo, useMemo, useState } from "react"
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible"
import { clipDiff, parseDiff, type Diff, type DiffFile, type DiffLine } from "@/lib/diff"
import { cn } from "@/lib/utils"

// Past this many lines the viewer stops drawing and points to GitHub.
const MAX_LINES = 2000

const count = (n: number) => n.toLocaleString("en-US")

// DiffViewer shows the changes an agent made, folded into one summary line
// until someone opens it. fullURL is where the whole diff lives (the pull
// request's files tab), for diffs too big to draw.
export const DiffViewer = memo(function DiffViewer({ diff, fullURL }: { diff: string; fullURL?: string }) {
  const parsed = useMemo(() => parseDiff(diff), [diff])
  const [open, setOpen] = useState(false)
  const files = parsed.files.length
  return (
    // overflow-clip rounds the corners without becoming a scroll container, so
    // file headers still stick while the sheet scrolls.
    <Collapsible open={open} onOpenChange={setOpen} className="min-w-0 overflow-clip rounded-md border">
      <CollapsibleTrigger className="flex h-8 w-full items-center gap-1.5 rounded-md px-2.5 text-left text-xs outline-none hover:bg-accent/50 focus-visible:ring-2 focus-visible:ring-ring/50">
        <ChevronRight className={cn("size-3.5 text-muted-foreground transition-transform", open && "rotate-90")} />
        <span className="font-medium">Changes</span>
        {files > 0 && (
          <>
            <span className="text-muted-foreground">
              · {count(files)} {files === 1 ? "file" : "files"} ·
            </span>
            <span className="text-added tabular-nums">+{count(parsed.additions)}</span>
            <span className="text-removed tabular-nums">−{count(parsed.deletions)}</span>
          </>
        )}
      </CollapsibleTrigger>
      <CollapsibleContent className="border-t">
        {files > 0 ? <DiffBody diff={parsed} fullURL={fullURL} /> : <RawDiff text={diff} fullURL={fullURL} />}
      </CollapsibleContent>
    </Collapsible>
  )
})

function DiffBody({ diff, fullURL }: { diff: Diff; fullURL?: string }) {
  const clipped = useMemo(() => clipDiff(diff, MAX_LINES), [diff])
  const last = clipped.files.length - 1
  return (
    <div>
      {clipped.files.map((f, i) => (
        <FileView key={`${i}:${f.path}`} file={f} cut={clipped.partial && i === last} />
      ))}
      {clipped.hiddenLines > 0 && (
        <TooBig fullURL={fullURL}>
          Showing the first {count(MAX_LINES)} of {count(diff.lines)} lines
          {clipped.hiddenFiles > 0 && `; ${count(clipped.hiddenFiles)} more ${clipped.hiddenFiles === 1 ? "file isn't" : "files aren't"} shown`}.
        </TooBig>
      )}
    </div>
  )
}

function TooBig({ fullURL, children }: { fullURL?: string; children: React.ReactNode }) {
  return (
    <div className="flex flex-wrap items-center gap-x-3 gap-y-1 border-t px-3 py-2.5 text-xs text-muted-foreground">
      <span>{children}</span>
      {fullURL && (
        <a href={fullURL} target="_blank" rel="noopener noreferrer" className="inline-flex items-center gap-1 font-medium text-foreground underline-offset-2 hover:underline">
          See the full diff on GitHub <ExternalLink className="size-3" />
        </a>
      )}
    </div>
  )
}

const STATUS_TEXT: Record<DiffFile["status"], string | undefined> = {
  added: "new",
  deleted: "deleted",
  renamed: "renamed",
  modified: undefined,
}

function FileView({ file, cut }: { file: DiffFile; cut: boolean }) {
  const [open, setOpen] = useState(true)
  // Line-number gutters sized to the widest number in the file.
  const widest = file.lines.reduce((n, l) => Math.max(n, l.oldNo ?? 0, l.newNo ?? 0), 0)
  const gutter = `${Math.max(2, String(widest).length) + 2}ch`
  const status = STATUS_TEXT[file.status]
  return (
    <div className="border-b last:border-b-0">
      <button
        type="button"
        onClick={() => setOpen(!open)}
        aria-expanded={open}
        className="sticky top-0 z-10 flex w-full items-center gap-1.5 bg-muted px-2.5 py-1.5 text-left text-xs outline-none hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring/50 focus-visible:ring-inset"
      >
        <ChevronRight className={cn("size-3 shrink-0 text-muted-foreground transition-transform", open && "rotate-90")} />
        <span className="min-w-0 truncate font-mono" title={file.oldPath ? `${file.oldPath} → ${file.path}` : file.path}>
          {file.oldPath && <span className="text-muted-foreground">{file.oldPath} → </span>}
          {file.path}
        </span>
        {status && <span className="shrink-0 text-muted-foreground">{status}</span>}
        <span className="ml-auto flex shrink-0 gap-1.5 pl-2 tabular-nums">
          {file.additions > 0 && <span className="text-added">+{count(file.additions)}</span>}
          {file.deletions > 0 && <span className="text-removed">−{count(file.deletions)}</span>}
        </span>
      </button>
      {open &&
        (file.lines.length > 0 ? (
          <div className="py-0.5 font-mono text-[12px] leading-5 [tab-size:4]" style={{ "--gutter": gutter } as React.CSSProperties}>
            {file.lines.map((l, i) => (
              <Line key={i} line={l} />
            ))}
            {cut && <div className="px-3 text-muted-foreground select-none">⋯</div>}
          </div>
        ) : (
          <p className="px-3 py-2 text-xs text-muted-foreground">
            {file.binary ? "Binary file, not shown." : file.status === "renamed" ? "Renamed without changes." : "No line changes."}
          </p>
        ))}
    </div>
  )
}

const ROW: Record<DiffLine["kind"], string> = {
  add: "bg-added/10 dark:bg-added/15",
  del: "bg-removed/10 dark:bg-removed/15",
  ctx: "",
  hunk: "bg-accent/60 text-muted-foreground",
  note: "text-muted-foreground italic",
}

const MARK: Partial<Record<DiffLine["kind"], string>> = { add: "+", del: "−" }

function Line({ line: l }: { line: DiffLine }) {
  return (
    <div className={cn("flex", ROW[l.kind])}>
      <Gutter n={l.oldNo} kind={l.kind} />
      <Gutter n={l.newNo} kind={l.kind} />
      <span className={cn("w-5 shrink-0 text-center select-none", l.kind === "add" ? "text-added" : l.kind === "del" ? "text-removed" : "")}>
        {MARK[l.kind]}
      </span>
      {/* Long lines wrap, anywhere if they must (minified code), rather than widen the sheet. */}
      <span className="min-w-0 flex-1 pr-3 whitespace-pre-wrap wrap-anywhere">{l.text}</span>
    </div>
  )
}

function Gutter({ n, kind }: { n?: number; kind: DiffLine["kind"] }) {
  return (
    <span
      className={cn(
        "w-(--gutter) shrink-0 pr-2 text-right text-muted-foreground/70 tabular-nums select-none",
        kind === "add" && "bg-added/10 dark:bg-added/10",
        kind === "del" && "bg-removed/10 dark:bg-removed/10",
      )}
    >
      {n}
    </span>
  )
}

// RawDiff shows text that didn't parse as a unified diff, as-is.
function RawDiff({ text, fullURL }: { text: string; fullURL?: string }) {
  const lines = text.split("\n")
  const shown = lines.length > MAX_LINES ? lines.slice(0, MAX_LINES).join("\n") : text
  return (
    <>
      <pre className="px-3 py-2 font-mono text-[12px] leading-5 whitespace-pre-wrap wrap-anywhere">{shown}</pre>
      {lines.length > MAX_LINES && (
        <TooBig fullURL={fullURL}>
          Showing the first {count(MAX_LINES)} of {count(lines.length)} lines.
        </TooBig>
      )}
    </>
  )
}
