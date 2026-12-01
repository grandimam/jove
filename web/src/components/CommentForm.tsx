import { useEffect, useRef, useState } from "react"
import { Button } from "@/components/ui/button"
import { Textarea } from "@/components/ui/textarea"
import { MAX_COMMENT_LEN } from "@/lib/review"
import { cn } from "@/lib/utils"

// CommentForm is a markdown composer: new comments, edits and change
// requests. ⌘↵ sends; Escape cancels when there's something to cancel.
export function CommentForm({
  initial = "",
  placeholder,
  submitLabel,
  pending,
  autoFocus,
  onSubmit,
  onCancel,
  className,
}: {
  initial?: string
  placeholder: string
  submitLabel: string
  pending: boolean
  autoFocus?: boolean
  // reset clears the composer; call it once the text is saved.
  onSubmit: (body: string, reset: () => void) => void
  onCancel?: () => void
  className?: string
}) {
  const [body, setBody] = useState(initial)
  const form = useRef<HTMLFormElement>(null)

  // The sheet closes on Escape, and it hears the key before React does, so
  // listen earlier still: Escape in here cancels this form, not the sheet.
  useEffect(() => {
    if (!onCancel) return
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape" && form.current?.contains(e.target as Node)) {
        e.preventDefault()
        onCancel()
      }
    }
    window.addEventListener("keydown", onKey, { capture: true })
    return () => window.removeEventListener("keydown", onKey, { capture: true })
  }, [onCancel])

  const text = body.trim()
  const length = [...text].length
  const over = length - MAX_COMMENT_LEN
  const unchanged = initial !== "" && text === initial.trim()
  const disabled = !text || over > 0 || pending || unchanged

  function submit() {
    if (!disabled) onSubmit(text, () => setBody(""))
  }

  return (
    <form
      ref={form}
      className={cn("grid gap-2", className)}
      onSubmit={(e) => {
        e.preventDefault()
        submit()
      }}
      onKeyDown={(e) => {
        if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) {
          e.preventDefault()
          submit()
        }
      }}
    >
      <Textarea
        autoFocus={autoFocus}
        rows={3}
        placeholder={placeholder}
        value={body}
        aria-invalid={over > 0 || undefined}
        onChange={(e) => setBody(e.target.value)}
        className="min-h-[76px] text-[13px] leading-relaxed md:text-[13px]"
      />
      <div className="flex items-center gap-2">
        <span className={cn("text-xs text-muted-foreground", over > 0 && "text-destructive")}>
          {over > 0
            ? `${over.toLocaleString()} characters too long`
            : length > MAX_COMMENT_LEN * 0.9
              ? `${(MAX_COMMENT_LEN - length).toLocaleString()} characters left`
              : "Markdown works · ⌘↵ to send"}
        </span>
        <div className="ml-auto flex gap-1.5">
          {onCancel && (
            <Button type="button" variant="ghost" size="sm" className="h-7" onClick={onCancel}>
              Cancel
            </Button>
          )}
          <Button type="submit" size="sm" className="h-7" disabled={disabled}>
            {submitLabel}
          </Button>
        </div>
      </div>
    </form>
  )
}
