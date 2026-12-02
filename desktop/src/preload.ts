// The preload gives the web app window.jove, its way to the runners on this
// computer. It runs sandboxed, so it can't load other files: the channel
// names below repeat IPC in types.ts (a test checks they match), and types
// are imported for checking only.
import { contextBridge, ipcRenderer, type IpcRendererEvent } from "electron"
import type { DesktopBridge, LocalRunner, StartOptions } from "./types"

function arg(name: string): string | undefined {
  const prefix = `--${name}=`
  return process.argv.find((a) => a.startsWith(prefix))?.slice(prefix.length)
}

const origin = arg("jove-origin")

// Only the jove server's own pages get the bridge, not GitHub's while you
// sign in. The main process checks the sender again on every call.
if (origin && window.location.origin === origin) {
  const bridge: DesktopBridge = {
    desktop: true,
    version: arg("jove-version") ?? "",
    platform: process.platform,
    listRunners: () => ipcRenderer.invoke("jove:runners:list"),
    startRunner: (o: StartOptions) =>
      ipcRenderer.invoke("jove:runners:start", {
        project: String(o.project),
        agent: String(o.agent),
        trustTasks: !!o.trustTasks,
        ...(o.name === undefined ? {} : { name: String(o.name) }),
      }),
    stopRunner: (name: string) => ipcRenderer.invoke("jove:runners:stop", String(name)),
    showLog: (name: string) => ipcRenderer.invoke("jove:runners:log", String(name)),
    onRunners: (listener: (runners: LocalRunner[]) => void) => {
      const handler = (_e: IpcRendererEvent, runners: LocalRunner[]) => listener(runners)
      ipcRenderer.on("jove:runners:changed", handler)
      return () => {
        ipcRenderer.removeListener("jove:runners:changed", handler)
      }
    },
  }
  contextBridge.exposeInMainWorld("jove", bridge)
}
