// node --test src/lib/api.test.ts
import assert from "node:assert/strict"
import { test } from "node:test"
import { ApiError, askBrowserAuth, deleteFile, generateKey, keyTooShort, MIN_KEY_LENGTH, uploadRemote } from "./api.ts"
import type { Site } from "./state.ts"

const site: Site = {
  name: "linx",
  path: "/linx/",
  selifPath: "selif/",
  url: "http://localhost:5173/linx/",
  auth: "none",
  forceRandom: false,
  maxSize: 1000,
  remoteUploads: true,
  expiry: [],
  nav: [],
}

type FetchCall = { url: string; init: RequestInit }

async function withFetch<T>(
  respond: (call: FetchCall) => Response | Promise<Response>,
  run: (calls: FetchCall[]) => Promise<T>,
): Promise<T> {
  const original = globalThis.fetch
  const calls: FetchCall[] = []
  globalThis.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
    const call = { url: String(input), init: init ?? {} }
    calls.push(call)
    return respond(call)
  }) as typeof fetch
  try {
    return await run(calls)
  } finally {
    globalThis.fetch = original
  }
}

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } })

const result = {
  url: "/linx/a.jpg",
  direct_url: "/linx/selif/a.jpg",
  filename: "a.jpg",
  delete_key: "d",
  access_key: "",
  expiry: "1200",
  size: "12",
  mimetype: "image/jpeg",
  sha256sum: "0".repeat(64),
}

test("a delete asks for JSON and carries both keys", async () => {
  await withFetch(() => new Response("DELETED"), async (calls) => {
    const signal = new AbortController().signal
    await deleteFile(site, "a b.txt", "delete-secret", "api-secret", signal)

    assert.equal(calls.length, 1)
    const [call] = calls
    assert.equal(call.url, "/linx/a%20b.txt")
    assert.equal(call.init.method, "DELETE")
    assert.equal(call.init.credentials, "same-origin")
    assert.equal(call.init.signal, signal)
    const headers = call.init.headers as Record<string, string>
    assert.equal(headers.Accept, "application/json")
    assert.equal(headers["Linx-Delete-Key"], "delete-secret")
    assert.equal(headers["Linx-Api-Key"], "api-secret")
  })
})

test("a delete shows the server's error for a 401", async () => {
  const message = "This instance is not configured with that key."
  await withFetch(() => json({ code: "api_key_required", error: message }, 401), async () => {
    await assert.rejects(deleteFile(site, "a.jpg", "wrong"), (err: unknown) => {
      assert.ok(err instanceof ApiError)
      assert.equal(err.status, 401)
      assert.equal(err.code, "unauthorized")
      assert.equal(err.message, message)
      return true
    })
  })
})

test("an invalid delete key is not reported as a missing API key", async () => {
  await withFetch(() => json({ code: "invalid_delete_key", error: "The deletion key is wrong." }, 401), async () => {
    await assert.rejects(deleteFile(site, "a.jpg", "wrong"), (err: unknown) => {
      assert.ok(err instanceof ApiError)
      assert.equal(err.message, "The deletion key is wrong.")
      assert.notEqual(err.message, "This delete needs an API key.")
      return true
    })
  })
})

test("an older server's HTML refusal leaves a plain sentence", async () => {
  await withFetch(() => new Response("<!doctype html><h1>401 Unauthorized</h1>", { status: 401 }), async () => {
    await assert.rejects(deleteFile(site, "a.jpg", "wrong"), (err: unknown) => {
      assert.ok(err instanceof ApiError)
      assert.equal(err.message, "The deletion key was refused.")
      assert.ok(!err.message.includes("<"))
      return true
    })
  })
})

test("a 401 without an error line falls back to the server's code", async () => {
  await withFetch(() => json({ code: "api_key_required" }, 401), async () => {
    await assert.rejects(deleteFile(site, "a.jpg", "wrong"), (err: unknown) => {
      assert.ok(err instanceof ApiError)
      assert.equal(err.message, "This delete needs an API key.")
      return true
    })
  })
})

test("a remote upload is a POST with URL and options in the encoded body", async () => {
  await withFetch(() => json(result), async (calls) => {
    const signal = new AbortController().signal
    const uploaded = await uploadRemote(site, "https://example.org/a b.jpg", {
      expiry: 1200,
      randomize: true,
      accessKey: "open sesame",
      apiKey: "api-secret",
    }, signal)

    assert.equal(uploaded.filename, "a.jpg")
    assert.equal(calls.length, 1)
    const [call] = calls
    assert.equal(call.url, "/linx/upload/remote")
    assert.equal(call.init.method, "POST")
    assert.equal(call.init.credentials, "same-origin")
    assert.equal(call.init.cache, "no-store")
    assert.equal(call.init.signal, signal)

    const headers = call.init.headers as Record<string, string>
    assert.equal(headers.Accept, "application/json")
    assert.equal(headers["X-Requested-With"], "linx")
    assert.equal(headers["Content-Type"], "application/x-www-form-urlencoded")
    assert.equal(headers["Linx-Api-Key"], "api-secret")

    const body = call.init.body
    assert.ok(body instanceof URLSearchParams)
    assert.equal(body.get("url"), "https://example.org/a b.jpg")
    assert.equal(body.get("randomize"), "yes")
    assert.equal(body.get("expiry"), "1200")
    assert.equal(body.get("access_key"), "open sesame")
  })
})

test("a remote upload leaves out options that were not chosen", async () => {
  await withFetch(() => json(result), async (calls) => {
    await uploadRemote(site, "https://example.org/a.jpg", { expiry: 0, randomize: false })
    const body = calls[0].init.body
    assert.ok(body instanceof URLSearchParams)
    assert.equal(body.has("randomize"), false)
    assert.equal(body.has("expiry"), false)
    assert.equal(body.has("access_key"), false)
  })
})

test("a remote upload reports a JSON error", async () => {
  await withFetch(() => json({ error: "Could not retrieve URL: invalid URL" }, 400), async () => {
    await assert.rejects(uploadRemote(site, "not a url", { expiry: 0, randomize: false }), (err: unknown) => {
      assert.ok(err instanceof ApiError)
      assert.equal(err.status, 400)
      assert.equal(err.message, "Could not retrieve URL: invalid URL")
      return true
    })
  })
})

test("a success that is not JSON is a bad answer, not a syntax error", async () => {
  await withFetch(() => new Response("<html>a page</html>"), async () => {
    await assert.rejects(uploadRemote(site, "https://example.org/a.jpg", { expiry: 0, randomize: false }), (err: unknown) => {
      assert.ok(err instanceof ApiError)
      assert.equal(err.code, "bad-response")
      return true
    })
  })
})

test("canceling a remote upload is an abort, not a network failure", async () => {
  await withFetch(() => {
    throw new DOMException("The operation was aborted.", "AbortError")
  }, async () => {
    await assert.rejects(uploadRemote(site, "https://example.org/a.jpg", { expiry: 0, randomize: false }), (err: unknown) => {
      assert.ok(err instanceof ApiError)
      assert.equal(err.code, "aborted")
      return true
    })
  })
})

test("the Basic-auth probe can be canceled without turning into a missing key", async () => {
  await withFetch(() => {
    throw new DOMException("The operation was aborted.", "AbortError")
  }, async () => {
    await assert.rejects(askBrowserAuth(site), (err: unknown) => {
      assert.ok(err instanceof ApiError)
      assert.equal(err.code, "aborted")
      return true
    })
  })
})

test("an already aborted Basic-auth probe never reaches the server", async () => {
  await withFetch(() => new Response(null, { status: 200 }), async (calls) => {
    const controller = new AbortController()
    controller.abort()
    await assert.rejects(askBrowserAuth(site, controller.signal), (err: unknown) => {
      assert.ok(err instanceof ApiError)
      assert.equal(err.code, "aborted")
      return true
    })
    assert.equal(calls.length, 0)
  })
})

test("a chosen key must be at least eight characters, an empty one is fine", () => {
  assert.equal(MIN_KEY_LENGTH, 8)
  assert.equal(keyTooShort(""), false)
  assert.equal(keyTooShort("1234567"), true)
  assert.equal(keyTooShort("12345678"), false)
  // counted in characters, not bytes: an eight-letter word with an accent still passes
  assert.equal(keyTooShort("pässwörd"), false)
})

test("a generated key is long, from the safe alphabet, and different each time", () => {
  const alphabet = "abcdefghijkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"
  const first = generateKey()
  assert.equal(first.length, 24)
  for (const c of first) assert.ok(alphabet.includes(c), `${c} is outside the alphabet`)
  // no look-alikes: 0/O, 1/l/I would make a key read aloud wrong
  for (const c of "0O1lI") assert.ok(!first.includes(c))
  assert.notEqual(first, generateKey())
  assert.equal(generateKey(8).length, 8)
})
