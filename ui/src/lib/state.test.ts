// node --test src/lib/state.test.ts
import assert from "node:assert/strict"
import { test } from "node:test"
import { defaultExpiry, isNavCurrent, type Site } from "./state.ts"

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

test("a custom page is current by the address the browser is on", () => {
  // "About us" is served from about_us/: the link's actual path decides, not the name's spaces
  assert.equal(isNavCurrent("/linx/about_us/", site, "custom", "About us", "/linx/about_us/"), true)
  assert.equal(isNavCurrent("/linx/about_us/", site, "custom", "About us", "/linx/contact/"), false)
  assert.equal(isNavCurrent("/linx/about/", site, "custom", "About", "/linx/contact/"), false)
  // the browser's path is percent-encoded, the nav's href is not
  assert.equal(isNavCurrent("/linx/About Us/", site, "custom", "About Us", "/linx/About%20Us/"), true)
})

test("without a live address, a custom page falls back to its name", () => {
  assert.equal(isNavCurrent("/linx/about/", site, "custom", "About"), true)
  assert.equal(isNavCurrent("/linx/about_us/", site, "custom", "About us"), true)
  assert.equal(isNavCurrent("/linx/about-us/", site, "custom", "About us"), true)
  assert.equal(isNavCurrent("/linx/contact/", site, "custom", "About"), false)
})

test("the default expiry is the last choice the server offers", () => {
  assert.equal(defaultExpiry({ ...site, expiry: [{ seconds: 60, label: "1 minute" }, { seconds: 0, label: "never" }] })?.seconds, 0)
  assert.equal(defaultExpiry({ ...site, expiry: [{ seconds: 60, label: "1 minute" }, { seconds: 300, label: "5 minutes" }] })?.label, "5 minutes")
  assert.equal(defaultExpiry(site), undefined)
})
