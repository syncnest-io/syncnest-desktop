import type { DirectoryEntry } from '../../../bindings/github.com/syncnest-io/syncnest-desktop/internal/transport'

export type EntryConflictOperation = '复制' | '移动' | '导入'

export type EntryConflict = {
  operation: EntryConflictOperation
  sourceNames: string[]
  destinationName: string
  existingNames: string[]
  overwriteRequest?: {
    kind: 'copy' | 'import'
    rootPath: string
    sourcePaths: string[]
    destinationPath: string
    errorPlacement: 'browser' | 'top'
  }
}

export type RenameEntriesResult = {
  entries: DirectoryEntry[]
  selectedPaths: string[]
  clipboardEntries: Array<{ path: string; name: string }>
}

export function replacePathPrefix(path: string, oldPath: string, newPath: string) {
  const separator = oldPath.includes('\\') ? '\\' : '/'
  return path === oldPath || path.startsWith(`${oldPath}${separator}`)
    ? `${newPath}${path.slice(oldPath.length)}`
    : path
}

export function renameEntryState(
  entries: DirectoryEntry[],
  selectedPaths: string[],
  clipboardEntries: Array<{ path: string; name: string }> | null,
  oldPath: string,
  name: string,
): RenameEntriesResult {
  const parentEnd = Math.max(oldPath.lastIndexOf('/'), oldPath.lastIndexOf('\\'))
  const separator = oldPath.includes('\\') ? '\\' : '/'
  const newPath = `${oldPath.slice(0, parentEnd)}${separator}${name}`
  const renamePath = (path: string) => replacePathPrefix(path, oldPath, newPath)

  return {
    entries: entries.map((entry) => ({
      ...entry,
      path: renamePath(entry.path),
      name: entry.path === oldPath ? name : entry.name,
    })),
    selectedPaths: selectedPaths.map(renamePath),
    clipboardEntries: clipboardEntries?.map((entry) => ({
      ...entry,
      path: renamePath(entry.path),
      name: entry.path === oldPath ? name : entry.name,
    })) ?? [],
  }
}

export function removeEntryState(
  entries: DirectoryEntry[],
  selectedPaths: string[],
  deletedPaths: Set<string>,
) {
  return {
    entries: entries.filter((entry) => !deletedPaths.has(entry.path)),
    selectedPaths: selectedPaths.filter((path) => !deletedPaths.has(path)),
  }
}

export function createEntryConflict(
  operation: EntryConflictOperation,
  sourceNames: string[],
  destinationName: string,
  existingNames: string[] | null | undefined,
  fallbackName: string,
  overwriteRequest?: EntryConflict['overwriteRequest'],
): EntryConflict {
  return {
    operation,
    sourceNames,
    destinationName,
    existingNames: existingNames?.length ? existingNames : [fallbackName],
    overwriteRequest,
  }
}
