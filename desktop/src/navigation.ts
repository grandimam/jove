// What the window may show. It shows the jove server, and GitHub for
// signing in and installing the jove GitHub App, which redirect back to the
// server. Everything else, such as a pull request's page, opens in your
// browser instead.

export function allowedInWindow(url: string, serverOrigin: string): boolean {
  const u = parse(url)
  if (!u) return false
  return u.origin === serverOrigin || (u.protocol === "https:" && u.hostname === "github.com")
}

// openableExternally keeps the browser hand-off to web pages: no file:,
// custom schemes or other ways to start programs.
export function openableExternally(url: string): boolean {
  const u = parse(url)
  return !!u && (u.protocol === "https:" || u.protocol === "http:")
}

// normalizeServer turns a server address into its origin:
// "https://jove.run/" → "https://jove.run".
export function normalizeServer(server: string): string {
  const u = parse(server)
  if (!u || (u.protocol !== "https:" && u.protocol !== "http:")) throw new Error(`"${server}" isn't a jove server address`)
  return u.origin
}

function parse(url: string): URL | undefined {
  try {
    return new URL(url)
  } catch {
    return undefined
  }
}
