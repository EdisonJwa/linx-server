// A small FIFO queue for uploads: the first few run at once, the rest wait in order, and every job
// keeps the options it was queued with (a later change of the form does not reach a waiting file).
// The queue owns each running job's abort signal, so canceling works while a job waits as well as
// while it runs: a waiting job leaves the line, a running one is aborted.

export type QueuedUpload<T> = {
  id: number
  /** the form's choices at the moment this file joined the queue */
  options: T
  start: (options: T, signal: AbortSignal) => Promise<void>
}

export type CancelResult = 'queued' | 'running' | null

export class UploadQueue<T> {
  readonly limit: number
  private readonly pending: QueuedUpload<T>[] = []
  private readonly running = new Map<number, AbortController>()
  private runningCount = 0

  constructor(limit: number) {
    this.limit = Math.max(1, Math.floor(limit))
  }

  /** Add a job and start as many waiting jobs as the limit allows. */
  add(job: QueuedUpload<T>): void {
    this.pending.push(job)
    this.pump()
  }

  /**
   * Cancel a job by id. A waiting job is taken out of the line; a running one is aborted and
   * settles on its own. null means the job already finished (or was never here).
   */
  cancel(id: number): CancelResult {
    const index = this.pending.findIndex((job) => job.id === id)
    if (index >= 0) {
      this.pending.splice(index, 1)
      return 'queued'
    }
    const controller = this.running.get(id)
    if (!controller) return null
    controller.abort()
    return 'running'
  }

  get activeCount(): number {
    return this.runningCount
  }

  get waitingCount(): number {
    return this.pending.length
  }

  private pump(): void {
    while (this.runningCount < this.limit && this.pending.length > 0) {
      const job = this.pending.shift()
      if (!job) return
      const controller = new AbortController()
      this.running.set(job.id, controller)
      this.runningCount += 1
      // A job's failure is reported by the job itself; the queue only keeps the line moving.
      void Promise.resolve()
        .then(() => job.start(job.options, controller.signal))
        .catch(() => {})
        .finally(() => {
          this.running.delete(job.id)
          this.runningCount -= 1
          this.pump()
        })
    }
  }
}
