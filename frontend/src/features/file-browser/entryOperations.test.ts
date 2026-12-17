import { describe, expect, it } from 'vitest'
import type { DirectoryEntry } from '../../../bindings/github.com/syncnest-io/syncnest-desktop/internal/transport'
import {
  createEntryConflict,
  removeEntryState,
  renameEntryState,
} from './entryOperations'

const entry = (path: string, name: string, isDirectory = false): DirectoryEntry => ({
  path,
  name,
  isDirectory,
  size: 1,
  modifiedAt: '2026-12-17T00:00:00Z',
  local: true,
  syncStatus: 'synced',
})

describe('file browser entry operations', () => {
  it('keeps a batch conflict usable when the server only returns one fallback name', () => {
    const conflict = createEntryConflict('复制', ['a.txt', 'b.txt'], '目标', [], 'a.txt', {
      kind: 'copy',
      rootPath: '/sync',
      sourcePaths: ['/sync/a.txt', '/sync/b.txt'],
      destinationPath: '/sync/目标',
      errorPlacement: 'browser',
    })

    expect(conflict.existingNames).toEqual(['a.txt'])
    expect(conflict.overwriteRequest?.sourcePaths).toHaveLength(2)
  })

  it('updates selected and clipboard paths when renaming a directory', () => {
    const result = renameEntryState(
      [entry('/sync/photos', 'photos', true), entry('/sync/photos/a.jpg', 'a.jpg')],
      ['/sync/photos', '/sync/photos/a.jpg'],
      [{ path: '/sync/photos/a.jpg', name: 'a.jpg' }],
      '/sync/photos',
      'pictures',
    )

    expect(result.entries.map((item) => item.path)).toEqual(['/sync/pictures', '/sync/pictures/a.jpg'])
    expect(result.selectedPaths).toEqual(['/sync/pictures', '/sync/pictures/a.jpg'])
    expect(result.clipboardEntries[0]).toEqual({ path: '/sync/pictures/a.jpg', name: 'a.jpg' })
  })

  it('removes only successfully deleted entries from a batch', () => {
    const result = removeEntryState(
      [entry('/sync/a.txt', 'a.txt'), entry('/sync/b.txt', 'b.txt')],
      ['/sync/a.txt', '/sync/b.txt'],
      new Set(['/sync/a.txt']),
    )

    expect(result.entries.map((item) => item.name)).toEqual(['b.txt'])
    expect(result.selectedPaths).toEqual(['/sync/b.txt'])
  })
})
