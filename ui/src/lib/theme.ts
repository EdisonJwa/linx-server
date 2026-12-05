// The visitor's theme choice: light, dark, or the system's. The server reads a
// cookie and writes data-theme on <html>, so the first paint is already in the
// chosen theme (no flash, and the no-JavaScript pages get it too); this module
// writes that cookie and updates the attribute when the button is used.
export type Theme = "light" | "dark" | "system"

const COOKIE = "linx-theme"

/** The choice in effect: the attribute the server wrote, or the system's. */
export function storedTheme(): Theme {
  const set = document.documentElement.dataset.theme
  return set === "light" || set === "dark" ? set : "system"
}

/** The theme on screen now (the system's when the choice is "system"). */
export function resolvedTheme(): Theme {
  const choice = storedTheme()
  if (choice !== "system") return choice
  return window.matchMedia("(prefers-color-scheme: dark)").matches ? "dark" : "light"
}

/** Applies a choice: the attribute the palette reads, and the cookie the server reads. */
export function applyTheme(choice: Theme) {
  const root = document.documentElement
  const color = (choice === "system" ? resolvedTheme() : choice) === "dark" ? "#141618" : "#ffffff"
  // the browser paints its own chrome with this (the server writes the same pairs)
  document.querySelectorAll<HTMLMetaElement>("meta[name=theme-color]").forEach((meta) => { meta.content = color })
  if (choice === "system") {
    delete root.dataset.theme
    // the system's choice is the absence of a choice: let the cookie expire
    document.cookie = `${COOKIE}=; path=/; max-age=0; samesite=lax`
  } else {
    root.dataset.theme = choice
    document.cookie = `${COOKIE}=${choice}; path=/; max-age=31536000; samesite=lax`
  }
}

/** The next choice in the cycle the button walks: system, light, dark, system. */
export function nextTheme(choice: Theme): Theme {
  return choice === "system" ? "light" : choice === "light" ? "dark" : "system"
}
