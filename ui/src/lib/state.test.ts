// node --test src/lib/state.test.ts
import assert from "node:assert/strict"
import { test } from "node:test"
import { isNavCurrent, type Site } from "./state.ts"

const site: Site = {
  name: "linx",
  path: "/linx/",
  selifPath: "selif/",
  url: "http://localhost:5173/linx/",
  auth: "none",
  forceRandom: false,
  maxSize: 1,
  remoteUploads: false,
  expiry: [],
  nav: [],
}

const root = { ...site, path: "/", url: "http://localhost:5173/" }

test("the current page is found under the instance's prefix", () => {
  assert.equal(isNavCurrent("/linx/", site, "home"), true)
  assert.equal(isNavCurrent("/linx/paste/", site, "paste"), true)
  assert.equal(isNavCurrent("/linx/API/", site, "api"), true)
})

test("another page, or a path outside the instance, is not current", () => {
  assert.equal(isNavCurrent("/linx/paste/", site, "api"), false)
  assert.equal(isNavCurrent("/paste/", site, "paste"), false)
  assert.equal(isNavCurrent("/linx/paste/", site, "home"), false)
})

test("a site at the root still marks its own pages", () => {
  assert.equal(isNavCurrent("/", root, "home"), true)
  assert.equal(isNavCurrent("/paste/", root, "paste"), true)
  assert.equal(isNavCurrent("/API/", root, "api"), true)
})

test("a custom page is current by its name, spaced or hyphenated", () => {
  assert.equal(isNavCurrent("/linx/about/", site, "custom", "About"), true)
  assert.equal(isNavCurrent("/linx/about-us/", site, "custom", "About us"), true)
  assert.equal(isNavCurrent("/linx/contact/", site, "custom", "About"), false)
})
