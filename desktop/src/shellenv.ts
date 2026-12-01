import { execFile } from "node:child_process"
import os from "node:os"
import path from "node:path"

// An app opened from the Dock or Finder doesn't get your shell's
// environment: its PATH is only /usr/bin:/bin:/usr/sbin:/sbin, so jove
// wouldn't find claude in ~/.local/bin, and CLAUDE_CODE_OAUTH_TOKEN set in
// your shell profile wouldn't reach the runner. So the app asks your login
// shell for its environment once, at start.

const MARKER = "__JOVE_ENV__"

// parseEnv reads `env -0` output printed between two markers, ignoring
// whatever the shell's startup files print around it.
export function parseEnv(output: string): Record<string, string> | undefined {
  const start = output.indexOf(MARKER)
  const end = output.lastIndexOf(MARKER)
  if (start < 0 || end <= start) return undefined
  const env: Record<string, string> = {}
  for (const entry of output.slice(start + MARKER.length, end).split("\0")) {
    const eq = entry.indexOf("=")
    if (eq > 0) env[entry.slice(0, eq).replace(/^\n+/, "")] = entry.slice(eq + 1)
  }
  return env
}

// Variables that describe the shell itself, or Electron, and shouldn't reach jove.
const DROP = ["_", "SHLVL", "PWD", "OLDPWD", "ELECTRON_RUN_AS_NODE", "ELECTRON_NO_ATTACH_CONSOLE"]

export function loginShellEnv(timeoutMs = 5000): Promise<Record<string, string>> {
  const base = { ...process.env } as Record<string, string>
  const shell = process.env.SHELL || (process.platform === "darwin" ? "/bin/zsh" : "/bin/bash")
  return new Promise((resolve) => {
    execFile(
      shell,
      ["-ilc", `printf '${MARKER}'; env -0; printf '${MARKER}'`],
      // DISABLE_AUTO_UPDATE keeps oh-my-zsh from asking to update.
      { timeout: timeoutMs, maxBuffer: 4 << 20, env: { ...base, DISABLE_AUTO_UPDATE: "true" } },
      (_err, stdout) => {
        const env = { ...base, ...(parseEnv(stdout ?? "") ?? fallbackPath(base)) }
        for (const k of DROP) delete env[k]
        resolve(env)
      },
    )
  })
}

// fallbackPath adds the usual install directories when the shell didn't answer.
function fallbackPath(env: Record<string, string>): Record<string, string> {
  const home = os.homedir()
  const extra = [path.join(home, ".local", "bin"), "/opt/homebrew/bin", "/usr/local/bin"]
  const current = (env.PATH ?? "").split(path.delimiter).filter(Boolean)
  return { PATH: [...extra.filter((d) => !current.includes(d)), ...current].join(path.delimiter) }
}
