import { Check, Copy } from "lucide-react"
import { Fragment, useState } from "react"
import { Button } from "@/components/ui/button"
import { cn } from "@/lib/utils"

// CopyCommand shows a shell command with a copy button. With wrap, long
// commands break between words instead of scrolling, so every flag stays in
// view and none is split at its hyphens.
export function CopyCommand({ command, className, wrap }: { command: string; className?: string; wrap?: boolean }) {
  const [copied, setCopied] = useState(false)
  return (
    <div className={cn("flex min-w-0 items-start gap-2 rounded-md border bg-muted/50 py-1.5 pr-1 pl-3 font-mono text-xs", className)}>
      <pre className={cn("min-w-0 flex-1 overflow-x-auto py-1", wrap ? "leading-5 whitespace-pre-wrap" : "whitespace-pre")}>
        {wrap
          ? command.split(" ").map((word, i) => (
              <Fragment key={i}>
                {i > 0 && " "}
                <span className="whitespace-nowrap">{word}</span>
              </Fragment>
            ))
          : command}
      </pre>
      <Button
        size="icon"
        variant="ghost"
        className="size-7 shrink-0"
        aria-label="Copy"
        onClick={async () => {
          await navigator.clipboard.writeText(command)
          setCopied(true)
          setTimeout(() => setCopied(false), 1500)
        }}
      >
        {copied ? <Check className="size-3.5" /> : <Copy className="size-3.5" />}
      </Button>
    </div>
  )
}
