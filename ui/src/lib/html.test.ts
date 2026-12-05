// node --test src/lib/html.test.ts
import assert from "node:assert/strict"
import { test } from "node:test"
import { customPageHtml, customPageParts, demoteHeadings } from "./html.ts"

test("headings step down one level and keep their attributes", () => {
  assert.equal(
    demoteHeadings('<h1 id="notes">Notes</h1><h2 class="a">One</h2><h6>Six</h6>'),
    '<h2 id="notes">Notes</h2><h3 class="a">One</h3><h6>Six</h6>',
  )
})

test("closing tags step down with their opening tag", () => {
  assert.equal(demoteHeadings("<h3>Three</h3>"), "<h4>Three</h4>")
})

test("text that only looks like a heading is left alone", () => {
  const code = "<pre><code>&lt;h1&gt;not a heading&lt;/h1&gt;</code></pre>"
  assert.equal(demoteHeadings(code), code)
})

test("a custom page's first h1 becomes its title", () => {
  assert.deepEqual(customPageParts('<p>Before</p><h1 id="about">About <em>us</em></h1><h2>More</h2>'), {
    title: 'About <em>us</em>',
    body: '<p>Before</p><h2>More</h2>',
  })
})

test("a custom page without an h1 has no title of its own", () => {
  assert.deepEqual(customPageParts("<p>Only words</p>"), { body: "<p>Only words</p>" })
})

test("a custom page keeps its authored title as the page's one h1", () => {
  assert.equal(
    customPageHtml('<h1 id="about">About <em>us</em></h1><h1>Second</h1><p>Words</p>', "About"),
    '<h1>About <em>us</em></h1><h2>Second</h2><p>Words</p>',
  )
})

test("a custom page without a title takes its name, as text", () => {
  assert.equal(customPageHtml("<p>Words</p>", 'A & B <"name">'), "<h1>A &amp; B &lt;&quot;name&quot;&gt;</h1><p>Words</p>")
})
