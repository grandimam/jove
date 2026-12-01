import { execFile, spawn, type ChildProcess } from "node:child_process"

// Jove runs the jove program the app carries. All of jove's logic lives
// there; the app only starts it with the right arguments and reads its
// --json output.
export class Jove {
  constructor(
    readonly bin: string,
    readonly server: string,
    private readonly env: () => Record<string, string>,
  ) {}

  // args puts the server first, so every command talks to the one the window shows.
  private args(args: string[]): string[] {
    return ["--server", this.server, ...args]
  }

  // json runs a command with --json and parses its output.
  json<T>(args: string[], timeoutMs = 30_000): Promise<T> {
    return new Promise((resolve, reject) => {
      execFile(this.bin, this.args(["--json", ...args]), { env: this.env(), timeout: timeoutMs, maxBuffer: 8 << 20 }, (err, stdout, stderr) => {
        if (err) return reject(new JoveError(lastLine(stderr) || err.message))
        try {
          resolve(JSON.parse(stdout) as T)
        } catch {
          reject(new JoveError(`unexpected output from jove ${args.join(" ")}`))
        }
      })
    })
  }

  // spawn starts a long-running command, such as a runner.
  spawn(args: string[]): ChildProcess {
    return spawn(this.bin, this.args(args), { env: this.env(), stdio: ["ignore", "pipe", "pipe"] })
  }
}

export class JoveError extends Error {}

// lastLine is jove's own explanation of a failure: the last line it printed,
// without the "jove: " prefix its errors start with.
export function lastLine(output: string): string {
  const lines = output.split("\n").map((l) => l.trim()).filter(Boolean)
  const line = lines[lines.length - 1] ?? ""
  return line.replace(/^jove: /, "")
}

// A runner as `jove runner list --json` describes it; only what the app uses.
export interface ServerRunner {
  name: string
  online: boolean
  current?: string
}
