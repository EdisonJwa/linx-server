// node --test src/lib/upload-queue.test.ts
import assert from "node:assert/strict"
import { test } from "node:test"
import { UploadQueue } from "./upload-queue.ts"

type Options = { expiry: number }

function gate() {
  let release!: () => void
  const promise = new Promise<void>((resolve) => {
    release = resolve
  })
  return { promise, release }
}

/** Let the queue's promise chain (start, settle, pump) run to its rest. */
async function rest() {
  for (let i = 0; i < 20; i++) await Promise.resolve()
}

test("three uploads run at once and the next starts as one finishes", async () => {
  const queue = new UploadQueue<Options>(3)
  const started: number[] = []
  const releases = new Map<number, () => void>()

  for (let id = 1; id <= 5; id++) {
    const waiting = gate()
    releases.set(id, waiting.release)
    queue.add({
      id,
      options: { expiry: id },
      start: async (options) => {
        started.push(options.expiry)
        await waiting.promise
      },
    })
  }

  await rest()
  assert.deepEqual(started, [1, 2, 3])
  assert.equal(queue.activeCount, 3)
  assert.equal(queue.waitingCount, 2)

  releases.get(1)?.()
  await rest()
  assert.deepEqual(started, [1, 2, 3, 4])
  assert.equal(queue.activeCount, 3)
  assert.equal(queue.waitingCount, 1)

  releases.get(2)?.()
  await rest()
  assert.deepEqual(started, [1, 2, 3, 4, 5])

  for (const release of releases.values()) release()
  await rest()
  assert.equal(queue.activeCount, 0)
  assert.equal(queue.waitingCount, 0)
})

test("a canceled waiting upload never starts and leaves the line", async () => {
  const queue = new UploadQueue<Options>(3)
  const started: number[] = []
  const releases = new Map<number, () => void>()

  for (let id = 1; id <= 5; id++) {
    const waiting = gate()
    releases.set(id, waiting.release)
    queue.add({
      id,
      options: { expiry: id },
      start: async (options) => {
        started.push(options.expiry)
        await waiting.promise
      },
    })
  }

  await rest()
  assert.equal(queue.cancel(5), "queued")
  assert.equal(queue.waitingCount, 1)

  for (const release of releases.values()) release()
  await rest()
  assert.deepEqual(started, [1, 2, 3, 4])
  assert.equal(queue.waitingCount, 0)
})

test("canceling a running upload aborts its own signal", async () => {
  const queue = new UploadQueue<Options>(1)
  const waiting = gate()
  let signal: AbortSignal | undefined

  queue.add({
    id: 7,
    options: { expiry: 60 },
    start: async (_options, aborted) => {
      signal = aborted
      await waiting.promise
    },
  })

  await rest()
  assert.ok(signal)
  assert.equal(signal.aborted, false)
  assert.equal(queue.cancel(7), "running")
  assert.equal(signal.aborted, true)

  waiting.release()
  await rest()
  assert.equal(queue.activeCount, 0)
  assert.equal(queue.cancel(7), null)
})

test("each queued upload keeps the options it was added with", async () => {
  const queue = new UploadQueue<Options>(1)
  const first = { expiry: 60 }
  const second = { expiry: 300 }
  const seen: Options[] = []
  const firstWaiting = gate()
  const secondWaiting = gate()

  queue.add({ id: 1, options: first, start: async (options) => { seen.push(options); await firstWaiting.promise } })
  queue.add({ id: 2, options: second, start: async (options) => { seen.push(options); await secondWaiting.promise } })

  await rest()
  assert.equal(seen.length, 1)
  assert.equal(seen[0], first)

  firstWaiting.release()
  await rest()
  assert.equal(seen.length, 2)
  assert.equal(seen[1], second)

  secondWaiting.release()
  await rest()
  assert.equal(queue.activeCount, 0)
})
