// Parses the unified diffs runners send back (`git diff` output) into files and
// lines the diff viewer can draw. Pure and dependency-free, so it's easy to test.

export type LineKind = "add" | "del" | "ctx" | "hunk" | "note"

export interface DiffLine {
  kind: LineKind
  text: string // without the leading "+", "-" or " "; the whole "@@ … @@" line for hunks
  oldNo?: number
  newNo?: number
}

export type FileStatus = "added" | "deleted" | "modified" | "renamed"

export interface DiffFile {
  path: string // the new path, or the old one when the file was deleted
  oldPath?: string // set when renamed
  status: FileStatus
  binary: boolean
  additions: number
  deletions: number
  lines: DiffLine[]
}

export interface Diff {
  files: DiffFile[]
  additions: number
  deletions: number
  lines: number // total lines across files, hunk headers included
}

const HUNK = /^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@/

export function parseDiff(text: string): Diff {
  const files: DiffFile[] = []
  let file: DiffFile | undefined
  let sawMarkers = false // the current file already had its ---/+++ lines
  let binaryPatch = false // skipping a "GIT binary patch" body
  let oldNo = 0
  let newNo = 0
  let oldLeft = 0 // lines still to come in the current hunk, per side
  let newLeft = 0

  const start = () => {
    file = { path: "", status: "modified", binary: false, additions: 0, deletions: 0, lines: [] }
    files.push(file)
    sawMarkers = false
    binaryPatch = false
    oldLeft = newLeft = 0
    return file
  }

  const lines = text.split("\n")
  if (lines.at(-1) === "") lines.pop() // the final newline doesn't start another line

  for (let i = 0; i < lines.length; i++) {
    let line = lines[i]
    if (line.endsWith("\r")) line = line.slice(0, -1)

    if (file && (oldLeft > 0 || newLeft > 0)) {
      const c = line[0]
      if (c === "+" && newLeft > 0) {
        file.lines.push({ kind: "add", text: line.slice(1), newNo: newNo++ })
        file.additions++
        newLeft--
        continue
      }
      if (c === "-" && oldLeft > 0) {
        file.lines.push({ kind: "del", text: line.slice(1), oldNo: oldNo++ })
        file.deletions++
        oldLeft--
        continue
      }
      // Some tools strip the space from empty context lines.
      if ((c === " " || line === "") && oldLeft > 0 && newLeft > 0) {
        file.lines.push({ kind: "ctx", text: line.slice(1), oldNo: oldNo++, newNo: newNo++ })
        oldLeft--
        newLeft--
        continue
      }
      if (c === "\\") {
        file.lines.push({ kind: "note", text: line.slice(1).trim() })
        continue
      }
      // The counts were off. Treat the line as a header instead.
      oldLeft = newLeft = 0
    }

    if (line.startsWith("diff --git ")) {
      const f = start()
      const paths = headerPaths(line.slice("diff --git ".length))
      if (paths) f.path = paths[1]
      continue
    }
    if (binaryPatch) continue

    const hunk = HUNK.exec(line)
    if (hunk) {
      const f = file ?? start()
      oldNo = Number(hunk[1])
      newNo = Number(hunk[3])
      oldLeft = hunk[2] === undefined ? 1 : Number(hunk[2])
      newLeft = hunk[4] === undefined ? 1 : Number(hunk[4])
      f.lines.push({ kind: "hunk", text: line })
      continue
    }

    if (line.startsWith("--- ") && lines[i + 1]?.startsWith("+++ ")) {
      // Without "diff --git" lines (plain `diff -u`), this pair starts a file.
      const f = !file || sawMarkers || file.lines.length > 0 ? start() : file
      sawMarkers = true
      const from = markerPath(line.slice(4))
      const to = markerPath(lines[++i].replace(/\r$/, "").slice(4))
      if (from === null) f.status = "added"
      if (to === null) f.status = "deleted"
      f.path = to ?? from ?? f.path
      if (from !== null && to !== null && from !== to) {
        f.status = "renamed"
        f.oldPath = from
      }
      continue
    }

    if (!file) continue // preamble, like a commit message before the first file
    if (line.startsWith("\\")) {
      file.lines.push({ kind: "note", text: line.slice(1).trim() })
    } else if (line.startsWith("new file mode")) {
      file.status = "added"
    } else if (line.startsWith("deleted file mode")) {
      file.status = "deleted"
    } else if (line.startsWith("rename from ")) {
      file.status = "renamed"
      file.oldPath = unquote(line.slice("rename from ".length))
    } else if (line.startsWith("rename to ")) {
      file.status = "renamed"
      file.path = unquote(line.slice("rename to ".length))
    } else if (line.startsWith("Binary files ") || line === "GIT binary patch") {
      file.binary = true
      binaryPatch = line === "GIT binary patch"
    }
  }

  let additions = 0
  let deletions = 0
  let total = 0
  for (const f of files) {
    additions += f.additions
    deletions += f.deletions
    total += f.lines.length
  }
  return { files, additions, deletions, lines: total }
}

export interface ClippedDiff {
  files: DiffFile[]
  partial: boolean // the last file shown is cut short
  hiddenLines: number
  hiddenFiles: number // files not shown at all
}

// clipDiff keeps the first `max` lines across all files, so a huge diff stays
// quick to draw.
export function clipDiff(diff: Diff, max: number): ClippedDiff {
  if (diff.lines <= max) return { files: diff.files, partial: false, hiddenLines: 0, hiddenFiles: 0 }
  const files: DiffFile[] = []
  let budget = max
  let partial = false
  let hiddenLines = 0
  let hiddenFiles = 0
  for (const f of diff.files) {
    if (budget <= 0) {
      hiddenFiles++
      hiddenLines += f.lines.length
    } else if (f.lines.length > budget) {
      files.push({ ...f, lines: f.lines.slice(0, budget) })
      hiddenLines += f.lines.length - budget
      partial = true
      budget = 0
    } else {
      files.push(f)
      budget -= f.lines.length
    }
  }
  return { files, partial, hiddenLines, hiddenFiles }
}

// headerPaths reads "a/<old> b/<new>" from a "diff --git" line. Unquoted paths
// with spaces are ambiguous, so it relies on both sides naming the same file,
// as they do unless it was renamed (and renames come with their own lines).
function headerPaths(rest: string): [string, string] | undefined {
  if (rest.startsWith('"')) {
    const end = closingQuote(rest, 0)
    if (end < 0) return undefined
    const a = unquote(rest.slice(0, end + 1))
    const b = unquote(rest.slice(end + 2))
    return [stripPrefix(a), stripPrefix(b)]
  }
  const half = (rest.length - 1) / 2
  if (Number.isInteger(half) && rest[half] === " " && rest.slice(2, half) === rest.slice(half + 3)) {
    return [stripPrefix(rest.slice(0, half)), stripPrefix(rest.slice(half + 1))]
  }
  const m = /^(.+?) ("?b\/.+)$/.exec(rest)
  return m ? [stripPrefix(unquote(m[1])), stripPrefix(unquote(m[2]))] : undefined
}

// markerPath reads the path from a "--- " or "+++ " line: null for /dev/null.
// git adds a tab after paths with spaces; plain diff adds a tab and a date.
function markerPath(rest: string): string | null {
  const path = rest.startsWith('"') ? unquote(rest.slice(0, closingQuote(rest, 0) + 1)) : rest.split("\t")[0]
  return path === "/dev/null" ? null : stripPrefix(path)
}

function stripPrefix(path: string) {
  return path.startsWith("a/") || path.startsWith("b/") ? path.slice(2) : path
}

function closingQuote(s: string, open: number) {
  for (let i = open + 1; i < s.length; i++) {
    if (s[i] === "\\") i++
    else if (s[i] === '"') return i
  }
  return -1
}

const ESCAPES: Record<string, string> = { a: "\x07", b: "\b", f: "\f", n: "\n", r: "\r", t: "\t", v: "\v" }

// unquote undoes git's C-style quoting of unusual paths, including octal
// escapes for UTF-8 bytes: "caf\303\251.txt" is café.txt.
export function unquote(s: string): string {
  if (s.length < 2 || !s.startsWith('"') || !s.endsWith('"')) return s
  const body = s.slice(1, -1)
  let out = ""
  let bytes: number[] = []
  const flush = () => {
    if (bytes.length === 0) return
    out += new TextDecoder().decode(new Uint8Array(bytes))
    bytes = []
  }
  for (let i = 0; i < body.length; i++) {
    const octal = body[i] === "\\" ? /^[0-7]{3}/.exec(body.slice(i + 1, i + 4)) : null
    if (octal) {
      bytes.push(parseInt(octal[0], 8))
      i += 3
      continue
    }
    flush()
    if (body[i] === "\\" && i + 1 < body.length) {
      const e = body[++i]
      out += ESCAPES[e] ?? e
    } else {
      out += body[i]
    }
  }
  flush()
  return out
}
