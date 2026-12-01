import { StrictMode } from "react"
import { createRoot } from "react-dom/client"
import { App } from "./App"
import "./index.css"

// In the desktop app, mark the page before it first renders, so the styles
// that make room for the macOS window buttons (index.css) don't shift it.
if (window.jove) document.documentElement.dataset.desktop = window.jove.platform

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <App />
  </StrictMode>,
)
