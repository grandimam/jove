// The jove desktop app: the board in a window, and runners without a
// terminal. It's a thin layer. The window shows the web app the jove server
// already serves, and the runners are the jove program the app carries,
// started as `jove runner start`. Everything else stays in Go and in web/.
import { app, BrowserWindow, ipcMain, Menu, nativeImage, session, shell, Tray, type IpcMainInvokeEvent, type MenuItemConstructorOptions } from "electron"
import fs from "node:fs"
import os from "node:os"
import path from "node:path"
import readline from "node:readline"
import { Jove, lastLine } from "./jove"
import { allowedInWindow, normalizeServer, openableExternally } from "./navigation"
import { RunnerManager } from "./runners"
import { loginShellEnv } from "./shellenv"
import { IPC, type LocalRunner, type StartOptions } from "./types"

const DEFAULT_SERVER = "http://localhost:7070"
const APP_ICON = path.join(__dirname, "..", "assets", "icon.png")
const DRAG_STRIP = `html::before{content:"";position:fixed;top:0;left:0;right:0;height:28px;-webkit-app-region:drag;z-index:2147483647}`

interface Settings {
  server?: string
  runners?: StartOptions[]
}

const settingsPath = () => path.join(app.getPath("userData"), "settings.json")

function loadSettings(): Settings {
  try {
    return JSON.parse(fs.readFileSync(settingsPath(), "utf8")) as Settings
  } catch {
    return {}
  }
}

function saveSettings(s: Settings) {
  fs.mkdirSync(path.dirname(settingsPath()), { recursive: true })
  fs.writeFileSync(settingsPath(), JSON.stringify(s, null, 2) + "\n")
}

// joveBin is the jove program: inside the app once packaged, else the one
// `make build` puts in bin/ (or JOVE_BIN).
function joveBin(): string {
  if (app.isPackaged) return path.join(process.resourcesPath, "bin", "jove")
  return process.env.JOVE_BIN || path.resolve(__dirname, "..", "..", "bin", "jove")
}

if (!app.requestSingleInstanceLock()) {
  // Another copy is open and already runs this computer's runners.
  app.quit()
} else {
  main()
}

function main() {
  const server = normalizeServer(process.env.JOVE_DESKTOP_SERVER || loadSettings().server || DEFAULT_SERVER)
  let env = { ...process.env } as Record<string, string>
  const envReady = loginShellEnv().then((e) => {
    env = e
  })
  const jove = new Jove(joveBin(), server, () => env)

  let win: BrowserWindow | undefined
  let tray: Tray | undefined
  let quitting = false

  const runners = new RunnerManager({
    jove,
    host: os.hostname(),
    logDir: path.join(app.getPath("logs"), "runners"),
    store: {
      load: () => loadSettings().runners ?? [],
      save: (list) => saveSettings({ ...loadSettings(), runners: list }),
    },
    signIn,
  })

  function showWindow() {
    if (!win || win.isDestroyed()) createWindow()
    else {
      win.show()
      win.focus()
    }
  }

  function createWindow() {
    win = new BrowserWindow({
      icon: APP_ICON, // the window's icon on Linux; macOS uses the app's
      // On macOS, no title bar: the traffic lights sit over the sidebar's
      // corner, and the web app leaves room for them (index.css).
      ...(process.platform === "darwin" ? { titleBarStyle: "hiddenInset" as const, trafficLightPosition: { x: 18, y: 18 } } : {}),
      width: 1280,
      height: 820,
      minWidth: 720,
      minHeight: 480,
      title: "jove",
      show: false,
      webPreferences: {
        preload: path.join(__dirname, "preload.js"),
        contextIsolation: true,
        sandbox: true,
        nodeIntegration: false,
        additionalArguments: [`--jove-origin=${server}`, `--jove-version=${app.getVersion()}`],
      },
    })
    const w = win
    w.once("ready-to-show", () => w.show())
    w.webContents.setWindowOpenHandler(({ url }) => {
      if (openableExternally(url)) void shell.openExternal(url)
      return { action: "deny" }
    })
    w.webContents.on("will-navigate", (e, url) => {
      if (allowedInWindow(url, server)) return
      e.preventDefault()
      if (openableExternally(url)) void shell.openExternal(url)
    })
    w.webContents.on("did-fail-load", (_e, code, description, url, isMainFrame) => {
      if (!isMainFrame || code === -3) return // -3: replaced by another navigation
      void w.loadURL(unreachablePage(server, description))
      setTimeout(() => !w.isDestroyed() && void w.loadURL(url), 5000)
    })
    // Pages other than jove's own (GitHub while you sign in, the page shown
    // when the server can't be reached) get a strip along the top to drag
    // the window by, since there's no title bar.
    w.webContents.on("dom-ready", () => {
      if (process.platform !== "darwin") return
      let origin = "null"
      try {
        origin = new URL(w.webContents.getURL()).origin
      } catch {}
      if (origin !== server) void w.webContents.insertCSS(DRAG_STRIP)
    })
    // Closing the window keeps the app, and its runners, going in the menu bar.
    w.on("close", (e) => {
      if (quitting) return
      e.preventDefault()
      w.hide()
    })
    void w.loadURL(server)
  }

  // signIn signs this computer's jove in, for the runners. `jove login`
  // asks the server for a code, and the window shows the page that approves
  // it, where you're usually signed in already.
  async function signIn(): Promise<void> {
    const proc = jove.spawn(["--json", "login", "--no-browser"])
    const output: string[] = []
    proc.stderr?.on("data", (d: Buffer) => output.push(d.toString()))
    let back: string | undefined
    readline.createInterface({ input: proc.stdout! }).once("line", (line) => {
      try {
        const pending = JSON.parse(line) as { verification_uri_complete: string }
        const approve = new URL(pending.verification_uri_complete, server).toString()
        showWindow()
        back = win?.webContents.getURL()
        void win?.loadURL(approve)
      } catch {
        output.push(line)
      }
    })
    const code = await new Promise<number | null>((resolve) => {
      proc.on("exit", resolve)
      proc.on("error", () => resolve(-1))
    })
    if (back && win && !win.isDestroyed() && new URL(win.webContents.getURL()).pathname === "/activate") void win.loadURL(back)
    if (code !== 0) throw new Error(lastLine(output.join("")) || "signing in didn't finish")
  }

  // trusted: only the jove server's pages in the app's own window may use
  // the runners.
  function trusted(e: IpcMainInvokeEvent): boolean {
    try {
      return !!win && e.sender === win.webContents && new URL(e.senderFrame?.url ?? "").origin === server
    } catch {
      return false
    }
  }

  function handle<A extends unknown[], R>(channel: string, fn: (...args: A) => R | Promise<R>) {
    ipcMain.handle(channel, async (e, ...args) => {
      if (!trusted(e)) throw new Error("not allowed from this page")
      await envReady
      return fn(...(args as A))
    })
  }

  handle(IPC.list, () => runners.list())
  handle(IPC.start, (o: StartOptions) => runners.start(o))
  handle(IPC.stop, (project: string) => runners.stop(project))
  handle(IPC.log, async (project: string) => {
    const p = runners.logPath(project)
    if (p && fs.existsSync(p)) await shell.openPath(p)
  })

  runners.on("changed", (list: LocalRunner[]) => {
    if (win && !win.isDestroyed()) win.webContents.send(IPC.changed, list)
    updateTray(list)
  })

  function updateTray(list: LocalRunner[]) {
    if (!tray) return
    const items: MenuItemConstructorOptions[] = [{ label: "Open jove", click: showWindow }, { type: "separator" }]
    if (list.length === 0) {
      items.push({ label: "No runners on this computer", enabled: false })
    } else {
      items.push({ label: "Runners", enabled: false })
      for (const r of list) {
        items.push({
          label: `${dot(r)}  ${r.project}`,
          submenu: [
            { label: describe(r), enabled: false },
            { type: "separator" },
            { label: "Show log", click: () => runners.logPath(r.project) && void shell.openPath(runners.logPath(r.project)!) },
            { label: "Stop", enabled: r.state !== "stopping", click: () => void runners.stop(r.project) },
          ],
        })
      }
    }
    items.push({ type: "separator" }, { label: `Server: ${new URL(server).host}`, enabled: false }, { label: "Quit jove", role: "quit" })
    tray.setContextMenu(Menu.buildFromTemplate(items))
    const working = list.filter((r) => r.current).length
    tray.setToolTip(working ? `jove: ${working} working` : list.length ? "jove: waiting for tasks" : "jove")
  }

  function createTray() {
    const icon = nativeImage.createFromPath(path.join(__dirname, "..", "assets", "trayTemplate.png"))
    icon.setTemplateImage(true)
    tray = new Tray(icon)
    updateTray(runners.list())
  }

  // Quitting hands each runner's task back to the queue before the app
  // exits. It exits rather than quitting again: a second app.quit() after a
  // cancelled one can stall before will-quit (seen when SIGTERM started the
  // quit), leaving the process running with its window closed, and once the
  // runners have stopped nothing else needs a graceful shutdown.
  app.on("before-quit", (e) => {
    e.preventDefault()
    if (quitting) return
    quitting = true
    void runners.stopAll().finally(() => app.exit(0))
  })
  app.on("second-instance", showWindow)
  app.on("activate", showWindow)
  app.on("window-all-closed", () => {
    // Keep running in the menu bar.
  })

  void app.whenReady().then(async () => {
    // A packaged app gets jove's icon from electron-builder; run from source
    // (`make desktop-dev`) the Dock would show Electron's own.
    if (process.platform === "darwin" && !app.isPackaged) app.dock?.setIcon(APP_ICON)
    // The board needs no camera, microphone, location or notifications yet.
    session.defaultSession.setPermissionRequestHandler((_wc, _permission, callback) => callback(false))
    createTray()
    createWindow()
    await envReady
    runners.restore()
  })
}

function dot(r: LocalRunner): string {
  if (r.state === "failed") return "⚠︎"
  if (r.state === "running") return r.current ? "●" : "○"
  return "◌"
}

function describe(r: LocalRunner): string {
  switch (r.state) {
    case "running":
      return r.current ? `Working on ${r.current}` : `Waiting for tasks · ${r.agent}`
    case "starting":
      return "Starting…"
    case "signing-in":
      return "Waiting for you to approve sign-in"
    case "stopping":
      return "Stopping…"
    case "failed":
      return `Stopped: ${truncate(r.error ?? "unknown error", 80)}`
  }
}

function truncate(s: string, n: number): string {
  return s.length > n ? s.slice(0, n - 1) + "…" : s
}

function unreachablePage(server: string, why: string): string {
  const esc = (s: string) => s.replace(/[&<>"]/g, (c) => `&#${c.charCodeAt(0)};`)
  const html = `<!doctype html><meta charset="utf-8"><title>jove</title>
<body style="font:14px -apple-system,system-ui,sans-serif;display:grid;place-items:center;height:100vh;margin:0;color:#555">
<div style="text-align:center"><p style="font-size:15px;color:#111">Can't reach ${esc(server)}</p><p>${esc(why)} · trying again…</p></div>`
  return `data:text/html;charset=utf-8,${encodeURIComponent(html)}`
}
