import { createContext, useContext } from "react"

// PublicMode is true when a signed-out visitor is browsing public pages:
// there's no sidebar, and actions turn into "sign in to …".
export const PublicMode = createContext(false)

export function usePublicMode() {
  return useContext(PublicMode)
}
