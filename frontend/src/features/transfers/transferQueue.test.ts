import { describe, expect, it } from 'vitest'
import {
  applyTransferProgress,
  mergeTransferBatch,
  pauseTransferItems,
  removeTransferOperation,
  resumeTransferItems,
  type TransferQueueItem,
} from './transferQueue'

const item = (operationId: string, path: string, state: TransferQueueItem['state'] = 'pending'): TransferQueueItem => ({
  id: `${operationId}-1`,
  operationId,
  rootPath: '/sync',
  path,
  name: path.split('/').pop() ?? path,
  isDirectory: false,
  size: 100,
  direction: 'upload',
  state,
  detail: '等待传输',
  transferred: 0,
  total: 100,
  bytesPerSecond: 0,
})

describe('transfer queue interactions', () => {
  it('updates only the matching active item when progress arrives', () => {
    const items = [item('one', '/sync/a.txt'), item('done', '/sync/a.txt', 'success'), item('two', '/sync/b.txt')]
    const next = applyTransferProgress(items, {
      direction: 'upload',
      rootPath: '/sync',
      path: '/sync/a.txt',
      transferred: 42,
      total: 100,
      bytesPerSecond: 8,
    })

    expect(next[0].state).toBe('transferring')
    expect(next[0].transferred).toBe(42)
    expect(next[1].state).toBe('success')
    expect(next[2].transferred).toBe(0)
  })

  it('keeps an active batch when a second batch is added', () => {
    const current = [item('one', '/sync/a.txt', 'transferring')]
    const next = mergeTransferBatch(current, [item('two', '/sync/b.txt')])
    expect(next.map((entry) => entry.operationId)).toEqual(['one', 'two'])
  })

  it('pauses, resumes, and cancels every item in one operation', () => {
    const items = [item('one', '/sync/a.txt'), { ...item('one', '/sync/b.txt'), id: 'one-2' }, item('two', '/sync/c.txt')]
    const paused = pauseTransferItems(items, 'one')
    expect(paused.slice(0, 2).every((entry) => entry.state === 'paused')).toBe(true)
    const resumed = resumeTransferItems(paused, 'one')
    expect(resumed.slice(0, 2).every((entry) => entry.state === 'pending')).toBe(true)
    expect(removeTransferOperation(resumed, 'one').map((entry) => entry.operationId)).toEqual(['two'])
  })
})
