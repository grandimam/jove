import { StrictMode } from "react"
import { createRoot } from "react-dom/client"
import { LocalLandingPage } from "./pages/LocalLandingPage"
import "./index.css"

// The public site has no router, auth provider, API client or board data.
createRoot(document.getElementById("root")!).render(<StrictMode><LocalLandingPage /></StrictMode>)
