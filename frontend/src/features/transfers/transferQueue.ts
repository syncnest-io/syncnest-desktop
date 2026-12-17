import type { DirectoryEntry } from '../../../bindings/github.com/syncnest-io/syncnest-desktop/internal/transport'

export type TransferDirection = 'upload' | 'download'
export type TransferItemState = 'pending' | 'transferring' | 'paused' | 'success' | 'error'

export type TransferQueueItem = {
  id: string
  operationId: string
  rootPath: string
  path: string
  name: string
  isDirectory: boolean
  size: number
  direction: TransferDirection
  state: TransferItemState
  detail: string
  transferred: number
  total: number
  bytesPerSecond: number
}

export type TransferOperation = {
  id: string
  rootPath: string
  path: string
  name: string
  isDirectory: boolean
  direction: TransferDirection
  itemIds: string[]
  previewEntries: DirectoryEntry[]
}

export type TransferRun = {
  operation: TransferOperation
  status: 'queued' | 'running' | 'paused' | 'cancelled' | 'done'
  taskID: string
  resume?: () => void
  wasPaused?: boolean
}

export type TransferProgress = {
  direction: TransferDirection
  rootPath: string
  path: string
  transferred: number
  total: number
  bytesPerSecond: number
}

export class TransferLimiter {
  private active = 0
  private limit: number
  private readonly queue: Array<() => void> = []

  constructor(limit: number) {
    this.limit = Math.max(1, limit)
  }

  setLimit(limit: number) {
    this.limit = Math.max(1, limit)
    this.drain()
  }

  run<T>(task: () => Promise<T>): Promise<T> {
    return new Promise<T>((resolve, reject) => {
      this.queue.push(() => {
        this.active += 1
        void Promise.resolve()
          .then(task)
          .then(resolve, reject)
          .finally(() => {
            this.active -= 1
            this.drain()
          })
      })
      this.drain()
    })
  }

  private drain() {
    while (this.active < this.limit && this.queue.length > 0) {
      this.queue.shift()?.()
    }
  }
}

export function normalizedTransferPath(path: string) {
  const normalized = path.replace(/\\/g, '/').replace(/\/+/g, '/').replace(/\/$/, '')
  return /^[A-Za-z]:\//.test(normalized) ? normalized.toLocaleLowerCase() : normalized
}

export function transferScheduleKey(operation: Pick<TransferOperation, 'direction' | 'rootPath' | 'path'>) {
  return `${operation.direction}\0${normalizedTransferPath(operation.rootPath)}\0${normalizedTransferPath(operation.path)}`
}

export function activeTransferItem(item: TransferQueueItem) {
  return item.state === 'pending' || item.state === 'transferring' || item.state === 'paused'
}

export function applyTransferProgress(
  items: TransferQueueItem[],
  progress: TransferProgress,
) {
  const rootKey = normalizedTransferPath(progress.rootPath)
  const pathKey = normalizedTransferPath(progress.path)
  return items.map((item) => (
    activeTransferItem(item) &&
    item.direction === progress.direction &&
    normalizedTransferPath(item.rootPath) === rootKey &&
    normalizedTransferPath(item.path) === pathKey
      ? {
          ...item,
          state: 'transferring' as const,
          detail: progress.direction === 'upload' ? '正在上传' : '正在下载',
          transferred: Math.max(0, progress.transferred),
          total: Math.max(0, progress.total),
          bytesPerSecond: Math.max(0, progress.bytesPerSecond),
        }
      : item
  ))
}

export function updateTransferOperation(
  items: TransferQueueItem[],
  operationId: string,
  update: (item: TransferQueueItem) => TransferQueueItem,
) {
  return items.map((item) => item.operationId === operationId ? update(item) : item)
}

export function pauseTransferItems(items: TransferQueueItem[], operationId: string) {
  return updateTransferOperation(items, operationId, (item) => ({
    ...item,
    state: 'paused',
    detail: '已暂停',
    bytesPerSecond: 0,
  }))
}

export function resumeTransferItems(items: TransferQueueItem[], operationId: string) {
  return updateTransferOperation(items, operationId, (item) => ({
    ...item,
    state: 'pending',
    detail: '等待继续传输',
    bytesPerSecond: 0,
  }))
}

export function removeTransferOperation(items: TransferQueueItem[], operationId: string) {
  return items.filter((item) => item.operationId !== operationId)
}

export function mergeTransferBatch(
  current: TransferQueueItem[],
  batch: TransferQueueItem[],
) {
  return current.some(activeTransferItem) ? [...current, ...batch] : batch
}
