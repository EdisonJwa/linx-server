// node --test src/lib/theme.test.ts
import assert from "node:assert/strict"
import { test } from "node:test"
import { applyTheme, nextTheme, resolvedTheme, storedTheme } from "./theme.ts"

// The module reads document.documentElement and window.matchMedia; a tiny
// stand-in gives each test the page it needs.
function page(theme?: "light" | "dark", systemDark = false) {
  const root: { dataset: Record<string, string> } = { dataset: {} }
  if (theme) root.dataset.theme = theme
  const cookie = { value: "" }
  ;(globalThis as Record<string, unknown>).document = {
    documentElement: root,
    querySelectorAll: () => [],
    set cookie(value: string) { cookie.value = value },
    get cookie() { return cookie.value },
  }
  ;(globalThis as Record<string, unknown>).window = {
    matchMedia: () => ({ matches: systemDark }),
  }
  return { root, cookie }
}

test("the cycle is system, light, dark, system", () => {
  assert.equal(nextTheme("system"), "light")
  assert.equal(nextTheme("light"), "dark")
  assert.equal(nextTheme("dark"), "system")
})

test("the choice is the attribute the server wrote, else the system's", () => {
  page("dark")
  assert.equal(storedTheme(), "dark")
  page()
  assert.equal(storedTheme(), "system")
})

test("the system's choice is its own setting", () => {
  page(undefined, true)
  assert.equal(resolvedTheme(), "dark")
  page(undefined, false)
  assert.equal(resolvedTheme(), "light")
})

test("applying a choice sets the attribute and the cookie", () => {
  const { root, cookie } = page()
  applyTheme("dark")
  assert.equal(root.dataset.theme, "dark")
  assert.match(cookie.value, /linx-theme=dark/)
  applyTheme("light")
  assert.equal(root.dataset.theme, "light")
  assert.match(cookie.value, /linx-theme=light/)
})

test("choosing the system drops the attribute and expires the cookie", () => {
  const { root, cookie } = page("dark")
  applyTheme("system")
  assert.equal(root.dataset.theme, undefined)
  assert.match(cookie.value, /max-age=0/)
})
