import { describe, expect, it } from "vitest"
import { clipDiff, parseDiff, unquote } from "./diff"

const GIT = `diff --git a/src/app.ts b/src/app.ts
index 3b18e51..a9c1f2e 100644
--- a/src/app.ts
+++ b/src/app.ts
@@ -1,4 +1,5 @@ import x
 import { a } from "./a"
-const port = 80
+const port = 8080
+const host = "0.0.0.0"

 serve(port)
@@ -10,2 +11,2 @@ function serve() {
-  return 1
+  return 2
 }
diff --git a/docs/new.md b/docs/new.md
new file mode 100644
index 0000000..e69de29
--- /dev/null
+++ b/docs/new.md
@@ -0,0 +1,2 @@
+# New
+-- not a header, just a line
diff --git a/old.txt b/old.txt
deleted file mode 100644
index 5716ca5..0000000
--- a/old.txt
+++ /dev/null
@@ -1 +0,0 @@
-bye
`

describe("parseDiff", () => {
  const d = parseDiff(GIT)

  it("finds every file with its status and counts", () => {
    expect(d.files.map((f) => [f.path, f.status, f.additions, f.deletions])).toEqual([
      ["src/app.ts", "modified", 3, 2],
      ["docs/new.md", "added", 2, 0],
      ["old.txt", "deleted", 0, 1],
    ])
    expect([d.additions, d.deletions]).toEqual([5, 3])
    expect(d.lines).toBe(d.files.reduce((n, f) => n + f.lines.length, 0))
  })

  it("numbers lines on each side", () => {
    const [app] = d.files
    expect(app.lines.slice(0, 6)).toEqual([
      { kind: "hunk", text: "@@ -1,4 +1,5 @@ import x" },
      { kind: "ctx", text: 'import { a } from "./a"', oldNo: 1, newNo: 1 },
      { kind: "del", text: "const port = 80", oldNo: 2 },
      { kind: "add", text: "const port = 8080", newNo: 2 },
      { kind: "add", text: 'const host = "0.0.0.0"', newNo: 3 },
      { kind: "ctx", text: "", oldNo: 3, newNo: 4 },
    ])
    expect(app.lines.find((l) => l.kind === "del" && l.text === "  return 1")?.oldNo).toBe(10)
    expect(app.lines.find((l) => l.kind === "add" && l.text === "  return 2")?.newNo).toBe(11)
  })

  it("reads lines that look like headers as content inside a hunk", () => {
    expect(d.files[1].lines.at(-1)).toEqual({ kind: "add", text: "-- not a header, just a line", newNo: 2 })
    const tricky = parseDiff("--- a/x\n+++ b/x\n@@ -1,2 +1,1 @@\n--- removed\n+++ added\n-gone\n")
    expect(tricky.files).toHaveLength(1)
    expect(tricky.files[0].lines.map((l) => l.kind)).toEqual(["hunk", "del", "add", "del"])
  })

  it("handles renames, binaries and missing newlines", () => {
    const r = parseDiff(`diff --git a/a.go b/b.go
similarity index 90%
rename from a.go
rename to b.go
index 1..2 100644
--- a/a.go
+++ b/b.go
@@ -1 +1 @@
-x
\\ No newline at end of file
+y
\\ No newline at end of file
diff --git a/logo.png b/logo.png
new file mode 100644
index 0000000..1111111
GIT binary patch
literal 4
LcmZQzWMT#Y01f~L

literal 0
HcmV?d00001

diff --git a/pic.jpg b/pic.jpg
index 1..2 100644
Binary files a/pic.jpg and b/pic.jpg differ
diff --git a/moved.txt b/renamed.txt
similarity index 100%
rename from moved.txt
rename to renamed.txt
`)
    expect(r.files.map((f) => [f.path, f.oldPath, f.status, f.binary])).toEqual([
      ["b.go", "a.go", "renamed", false],
      ["logo.png", undefined, "added", true],
      ["pic.jpg", undefined, "modified", true],
      ["renamed.txt", "moved.txt", "renamed", false],
    ])
    expect(r.files[0].lines.map((l) => l.kind)).toEqual(["hunk", "del", "note", "add", "note"])
    expect(r.files[0].lines[2].text).toBe("No newline at end of file")
    expect(r.files[1].lines).toEqual([])
  })

  it("reads paths with spaces and git's quoting", () => {
    const spaced = parseDiff(`diff --git a/my notes.md b/my notes.md
new file mode 100644
--- /dev/null
+++ b/my notes.md\t
@@ -0,0 +1 @@
+hi
diff --git a/two words.bin b/two words.bin
Binary files a/two words.bin and b/two words.bin differ
diff --git "a/caf\\303\\251.txt" "b/caf\\303\\251.txt"
--- "a/caf\\303\\251.txt"
+++ "b/caf\\303\\251.txt"
@@ -1 +1 @@
-a
+b
`)
    expect(spaced.files.map((f) => f.path)).toEqual(["my notes.md", "two words.bin", "café.txt"])
    expect(unquote('"tab\\there \\"q\\""')).toBe('tab\there "q"')
    expect(unquote("plain")).toBe("plain")
  })

  it("accepts plain diff -u output and CRLF", () => {
    const plain = parseDiff("--- a.txt\t2026-12-01 10:00\r\n+++ a.txt\t2026-12-01 10:01\r\n@@ -1 +1 @@\r\n-a\r\n+b\r\n--- b.txt\n+++ b.txt\n@@ -1 +1,2 @@\n x\n+y\n")
    expect(plain.files.map((f) => [f.path, f.additions, f.deletions])).toEqual([
      ["a.txt", 1, 1],
      ["b.txt", 1, 0],
    ])
    expect(plain.files[0].lines[1]).toEqual({ kind: "del", text: "a", oldNo: 1 })
  })

  it("returns nothing for an empty diff", () => {
    expect(parseDiff("")).toEqual({ files: [], additions: 0, deletions: 0, lines: 0 })
    expect(parseDiff("not a diff at all\n").files).toEqual([])
  })
})

describe("clipDiff", () => {
  const big = (files: number, linesEach: number) =>
    parseDiff(
      Array.from({ length: files }, (_, i) => {
        const body = Array.from({ length: linesEach - 1 }, (_, j) => `+line ${j}`).join("\n")
        return `diff --git a/f${i} b/f${i}\n--- /dev/null\n+++ b/f${i}\n@@ -0,0 +1,${linesEach - 1} @@\n${body}`
      }).join("\n"),
    )

  it("leaves small diffs alone", () => {
    const d = big(2, 10)
    expect(clipDiff(d, 2000)).toEqual({ files: d.files, partial: false, hiddenLines: 0, hiddenFiles: 0 })
  })

  it("cuts across files at the limit", () => {
    const d = big(5, 100) // 500 lines
    const c = clipDiff(d, 250)
    expect(c.files.map((f) => f.lines.length)).toEqual([100, 100, 50])
    expect(c).toMatchObject({ partial: true, hiddenLines: 250, hiddenFiles: 2 })
    expect(d.files[2].lines).toHaveLength(100) // the original is untouched
  })

  it("isn't partial when the cut falls between files", () => {
    const c = clipDiff(big(3, 100), 200)
    expect(c).toMatchObject({ partial: false, hiddenLines: 100, hiddenFiles: 1 })
  })
})
