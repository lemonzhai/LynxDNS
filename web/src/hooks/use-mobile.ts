import { useSyncExternalStore } from "react"

// Keep this query in sync with the phone variant in style.css.
const phoneQuery = "(width < 48rem), (orientation: landscape) and (max-height: 30rem) and (hover: none) and (pointer: coarse)"

function subscribe(listener: () => void) {
  const media = window.matchMedia(phoneQuery)
  media.addEventListener("change", listener)
  return () => media.removeEventListener("change", listener)
}

export function useIsMobile() {
  return useSyncExternalStore(subscribe, () => window.matchMedia(phoneQuery).matches)
}
