import { createContext, useContext } from "react"
import { cn } from "@/lib/utils"

// PublicMode is true when a signed-out visitor is browsing public pages:
// there's no sidebar, and actions turn into "sign in to …".
export const PublicMode = createContext(false)

export function usePublicMode() {
  return useContext(PublicMode)
}

// SITE_COLUMN is the website's content column (the landing page and its nav).
// Signed-out pages line up with it.
export const SITE_COLUMN = "mx-auto w-full max-w-6xl px-5 sm:px-8"

// usePageClass gives a page's content container: its signed-in layout, or
// for signed-out visitors the site column, so everything starts where the
// nav's logo does.
export function usePageClass(signedIn: string, visitor = "py-6") {
  return usePublicMode() ? cn(SITE_COLUMN, visitor) : signedIn
}
