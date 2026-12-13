import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import {
  CheckCircle2,
  CircleAlert,
  CloudDownload,
  CloudUpload,
  File,
  Folder,
  FolderOpen,
  LoaderCircle,
  Pause,
  Play,
  RefreshCw,
  Trash2,
  X,
} from 'lucide-react'
import {
  FolderService,
  type TransferRecord,
} from '../../bindings/github.com/syncnest-io/syncnest-desktop/internal/transport'

export type TransferDirection = 'upload' | 'download'
export type TransferActivityItem = {
  id: string
  operationId: string
  rootPath: string
  path: string
  name: string
  isDirectory: boolean
  size: number
  direction: TransferDirection
  state: 'pending' | 'transferring' | 'paused'
  detail: string
  transferred: number
  total: number
  bytesPerSecond: number
}

type DirectionFilter = 'all' | TransferDirection
type StateFilter = 'active' | 'success' | 'error'

type TransfersViewProps = {
  activeItems: TransferActivityItem[]
  direction: DirectionFilter
  revision: number
  onPause: (operationId: string) => void
  onResume: (operationId: string) => void
  onDelete: (operationId: string) => void
}

const historyLimit = 200

export function TransfersView({
  activeItems,
  direction,
  revision,
  onPause,
  onResume,
  onDelete,
}: TransfersViewProps) {
  const [records, setRecords] = useState<TransferRecord[]>([])
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [stateFilter, setStateFilter] = useState<StateFilter>('active')
  const [confirmingClear, setConfirmingClear] = useState(false)
  const [clearing, setClearing] = useState(false)
  const [clearError, setClearError] = useState('')
  const [actionError, setActionError] = useState('')
  const [deletingRecordID, setDeletingRecordID] = useState<number | null>(null)
  const requestSequence = useRef(0)

  const loadHistory = useCallback(async () => {
    if (stateFilter === 'active') {
      requestSequence.current += 1
      setRecords([])
      setLoading(false)
      setError('')
      return
    }
    const requestID = requestSequence.current + 1
    requestSequence.current = requestID
    setLoading(true)
    setError('')
    try {
      const result = await FolderService.ListTransferRecords(
        direction === 'all' ? '' : direction,
        stateFilter,
        historyLimit,
        0,
      )
      if (requestSequence.current === requestID) setRecords(result ?? [])
    } catch (reason) {
      if (requestSequence.current === requestID) {
        setError(reason instanceof Error ? reason.message : '无法读取传输记录')
      }
    } finally {
      if (requestSequence.current === requestID) setLoading(false)
    }
  }, [direction, revision, stateFilter])

  useEffect(() => {
    void loadHistory()
  }, [loadHistory])

  const totalBytes = useMemo(
    () => records.reduce((total, record) => total + Math.max(0, record.transferred), 0),
    [records],
  )

  const visibleActiveItems = useMemo(() => (
    direction === 'all' ? activeItems : activeItems.filter((item) => item.direction === direction)
  ), [activeItems, direction])

  const directionLabel = direction === 'all' ? '' : direction === 'upload' ? '上传' : '下载'
  const activeLabel = direction === 'upload' ? '上传中' : direction === 'download' ? '下载中' : '进行中'
  const stateLabel = stateFilter === 'success' ? '已完成' : '失败'
  const emptyTitle = direction === 'all'
    ? `还没有${stateLabel}记录`
    : `还没有${stateLabel}的${directionLabel}记录`
  const emptyDescription = direction === 'all'
    ? `${stateLabel}的传输记录会持久保存在这里。`
    : `${stateLabel}的${directionLabel}记录会持久保存在这里。`

  const openLocation = async (rootPath: string, path: string) => {
    setActionError('')
    try {
      await FolderService.OpenInFileManager(rootPath, path)
    } catch (reason) {
      try {
        await FolderService.OpenInFileManager(rootPath, rootPath)
        return
      } catch {
        setActionError(reason instanceof Error ? reason.message : '无法查看文件所在位置')
      }
    }
  }

  const deleteRecord = async (record: TransferRecord) => {
    setDeletingRecordID(record.id)
    setActionError('')
    try {
      await FolderService.DeleteTransferRecord(record.id)
      setRecords((current) => current.filter((item) => item.id !== record.id))
    } catch (reason) {
      setActionError(reason instanceof Error ? reason.message : '删除传输记录失败')
    } finally {
      setDeletingRecordID(null)
    }
  }

  const clearHistory = async () => {
    setClearing(true)
    setClearError('')
    try {
      await FolderService.ClearTransferRecords()
      setConfirmingClear(false)
      await loadHistory()
    } catch (reason) {
      setClearError(reason instanceof Error ? reason.message : '清空传输记录失败')
    } finally {
      setClearing(false)
    }
  }

  return (
    <section className="transfers-page" aria-labelledby="transfers-title">
      <header className="transfers-toolbar">
        <div className="transfers-toolbar-copy">
          <h1 id="transfers-title">传输</h1>
          <p>{direction === 'all' ? '查看当前传输任务和本机保存的上传、下载记录' : `仅显示${directionLabel}任务与记录`}</p>
        </div>
        {stateFilter !== 'active' && (
          <button
            className="transfers-refresh"
            type="button"
            onClick={() => void loadHistory()}
            disabled={loading}
            title="刷新传输记录"
            aria-label="刷新传输记录"
          >
            <RefreshCw className={loading ? 'spin' : undefined} size={14} />
            刷新
          </button>
        )}
      </header>

      <div className="transfers-scroll">
        <div className="transfers-content">
          <section className="transfers-section" aria-label="传输任务">
            <div className="transfers-filter-bar">
              <div className="transfers-filter-group" role="group" aria-label="传输状态">
                {([
                  ['active', activeLabel],
                  ['success', '已完成'],
                  ['error', '失败'],
                ] as const).map(([value, label]) => (
                  <button
                    className={stateFilter === value ? 'active' : ''}
                    type="button"
                    key={value}
                    onClick={() => setStateFilter(value)}
                    aria-pressed={stateFilter === value}
                  >
                    {label}
                  </button>
                ))}
              </div>
              <span className="transfers-summary">
                {stateFilter === 'active'
                  ? (visibleActiveItems.length > 0 ? `${visibleActiveItems.length} 项${activeLabel}` : `没有${activeLabel}的任务`)
                  : `${records.length} 条记录 · ${formatSize(totalBytes)}`}
              </span>
              {stateFilter !== 'active' && (
                <button
                  className="transfers-clear-button"
                  type="button"
                  onClick={() => {
                    setClearError('')
                    setConfirmingClear(true)
                  }}
                >
                  <Trash2 size={14} />
                  清空历史
                </button>
              )}
            </div>

            {actionError && (
              <div className="transfers-action-error" role="alert">
                <CircleAlert size={15} />
                <span>{actionError}</span>
                <button type="button" onClick={() => setActionError('')} title="关闭" aria-label="关闭">
                  <X size={13} />
                </button>
              </div>
            )}

            {stateFilter === 'active' ? (
              visibleActiveItems.length > 0 ? (
                <div className="transfer-activity-table" role="table" aria-label="进行中的传输任务">
                  <div className="transfer-activity-head" role="row">
                    <span role="columnheader">文件名</span>
                    <span aria-hidden="true" />
                    <span role="columnheader">大小</span>
                    <span role="columnheader">状态</span>
                  </div>
                  <div className="transfer-activity-list" role="rowgroup">
                    {visibleActiveItems.map((item) => {
                      const progress = transferPercent(item)
                      const statusText = item.state === 'paused'
                        ? '已暂停'
                        : item.state === 'pending'
                          ? '等待传输'
                          : item.direction === 'upload' ? '上传中' : '下载中'
                      return (
                        <article className={`transfer-activity-item ${item.state}`} key={item.id} role="row">
                          <div className="transfer-activity-name" role="cell">
                            <span className={`transfer-activity-icon${item.isDirectory ? ' directory' : ''}`}>
                              {item.isDirectory ? <Folder size={17} /> : <File size={17} />}
                            </span>
                            <div className="transfer-activity-name-copy">
                              <div className="transfer-activity-title">
                                <strong title={item.path}>{item.name}</strong>
                                <span className={`transfer-direction ${item.direction}`}>
                                  {item.direction === 'upload' ? <CloudUpload size={12} /> : <CloudDownload size={12} />}
                                  {item.direction === 'upload' ? '上传' : '下载'}
                                </span>
                              </div>
                              <span className="transfer-activity-path" title={item.path}>
                                {relativeTransferPath(item.rootPath, item.path)}
                                <span className="transfer-activity-compact-size">
                                  {' · '}
                                  {item.total > 0
                                    ? `${formatTransferSize(item.transferred)}/${formatTransferSize(item.total)}`
                                    : '—'}
                                </span>
                              </span>
                            </div>
                          </div>
                          <div className="transfer-activity-actions" role="cell">
                            {item.state === 'paused' ? (
                              <button
                                type="button"
                                onClick={() => onResume(item.operationId)}
                                title="继续传输"
                                aria-label="继续传输"
                              >
                                <Play size={15} />
                              </button>
                            ) : (
                              <button
                                type="button"
                                onClick={() => onPause(item.operationId)}
                                title="暂停传输"
                                aria-label="暂停传输"
                              >
                                <Pause size={15} />
                              </button>
                            )}
                            <button
                              type="button"
                              onClick={() => void openLocation(item.rootPath, item.path)}
                              title="查看文件所在位置"
                              aria-label="查看文件所在位置"
                            >
                              <FolderOpen size={15} />
                            </button>
                            <button
                              className="danger"
                              type="button"
                              onClick={() => onDelete(item.operationId)}
                              title="删除传输任务"
                              aria-label="删除传输任务"
                            >
                              <Trash2 size={15} />
                            </button>
                          </div>
                          <span className="transfer-activity-size" role="cell">
                            {item.total > 0
                              ? `${formatTransferSize(item.transferred)}/${formatTransferSize(item.total)}`
                              : '—'}
                          </span>
                          <div className={`transfer-activity-status ${item.state}`} role="cell">
                            <span className="transfer-activity-status-label">
                              {item.state === 'transferring' && item.bytesPerSecond > 0
                                ? `${statusText} · ${formatTransferSpeed(item.bytesPerSecond)}`
                                : statusText}
                            </span>
                            <span className="transfer-activity-progress" aria-hidden="true">
                              <span style={{ width: `${progress}%` }} />
                            </span>
                          </div>
                        </article>
                      )
                    })}
                  </div>
                </div>
              ) : (
                <p className="transfers-empty-line">当前没有{activeLabel}的传输</p>
              )
            ) : error ? (
              <div className="transfers-message error" role="alert">
                <CircleAlert size={22} />
                <div>
                  <strong>无法读取传输记录</strong>
                  <span>{error}</span>
                </div>
                <button type="button" onClick={() => void loadHistory()}>重试</button>
              </div>
            ) : loading && records.length === 0 ? (
              <div className="transfers-message">
                <RefreshCw className="spin" size={19} />
                <span>正在读取传输记录...</span>
              </div>
            ) : records.length === 0 ? (
              <div className="transfers-message empty">
                {stateFilter === 'success' ? <CheckCircle2 size={30} /> : <CircleAlert size={30} />}
                <div>
                  <strong>{emptyTitle}</strong>
                  <span>{emptyDescription}</span>
                </div>
              </div>
            ) : (
              <div className={`transfer-history-list${loading ? ' refreshing' : ''}`}>
                {records.map((record) => (
                  <article className={`transfer-history-item ${record.state}`} key={record.id}>
                    <span className={`transfer-history-icon ${record.direction}`}>
                      {record.direction === 'upload' ? <CloudUpload size={18} /> : <CloudDownload size={18} />}
                    </span>
                    <div className="transfer-history-copy">
                      <div className="transfer-history-title">
                        <strong title={record.path}>{record.name || record.relativePath || '未命名项目'}</strong>
                        <span className={`transfer-direction ${record.direction}`}>
                          {record.direction === 'upload' ? '上传' : '下载'}
                        </span>
                        {record.isDirectory && <span className="transfer-kind">文件夹</span>}
                      </div>
                      <span className="transfer-history-path" title={record.path}>
                        {record.relativePath || compactPath(record.rootPath, record.path)}
                      </span>
                      <span className={`transfer-history-detail${record.state === 'error' ? ' error' : ''}`}>
                        {record.state === 'error'
                          ? record.detail
                          : transferRecordSummary(record)}
                      </span>
                    </div>
                    <div className="transfer-history-meta">
                      <span className={`transfer-history-state ${record.state}`}>
                        {record.state === 'success' ? <CheckCircle2 size={13} /> : <CircleAlert size={13} />}
                        {record.state === 'success' ? '已完成' : '失败'}
                      </span>
                      <span>{record.transferred > 0 ? formatSize(record.transferred) : record.size > 0 ? formatSize(record.size) : '—'}</span>
                      <time dateTime={record.finishedAt} title={formatFullDate(record.finishedAt)}>
                        {formatHistoryTime(record.finishedAt)}
                      </time>
                      <div className="transfer-history-actions">
                        {record.state === 'success' ? (
                          <button
                            type="button"
                            onClick={() => void openLocation(record.rootPath, record.path)}
                            title="查看文件所在位置"
                            aria-label="查看文件所在位置"
                          >
                            <FolderOpen size={14} />
                          </button>
                        ) : (
                          <button
                            className="danger"
                            type="button"
                            onClick={() => void deleteRecord(record)}
                            disabled={deletingRecordID === record.id}
                            title="删除失败记录"
                            aria-label="删除失败记录"
                          >
                            {deletingRecordID === record.id
                              ? <LoaderCircle className="spin" size={14} />
                              : <Trash2 size={14} />}
                          </button>
                        )}
                      </div>
                    </div>
                  </article>
                ))}
              </div>
            )}
          </section>
        </div>
      </div>

      {confirmingClear && (
        <div
          className="dialog-backdrop"
          onMouseDown={() => {
            if (!clearing) setConfirmingClear(false)
          }}
        >
          <section
            className="confirm-dialog transfers-clear-dialog"
            role="alertdialog"
            aria-modal="true"
            aria-labelledby="clear-transfer-history-title"
            onMouseDown={(event) => event.stopPropagation()}
          >
            <button
              className="dialog-close"
              type="button"
              onClick={() => setConfirmingClear(false)}
              disabled={clearing}
              title="关闭"
              aria-label="关闭"
            >
              <X size={16} />
            </button>
            <div className="conflict-icon"><Trash2 size={20} /></div>
            <div className="dialog-copy">
              <h2 id="clear-transfer-history-title">清空传输历史？</h2>
              <p>已保存的上传和下载记录将从本机永久删除，当前进行中的任务不会受到影响。</p>
            </div>
            {clearError && <p className="dialog-error" role="alert">{clearError}</p>}
            <div className="dialog-actions">
              <button
                className="dialog-button"
                type="button"
                onClick={() => setConfirmingClear(false)}
                disabled={clearing}
              >
                取消
              </button>
              <button
                className="dialog-button danger"
                type="button"
                onClick={() => void clearHistory()}
                disabled={clearing}
              >
                {clearing ? <RefreshCw className="spin" size={14} /> : <Trash2 size={14} />}
                {clearing ? '正在清空' : '清空历史'}
              </button>
            </div>
          </section>
        </div>
      )}
    </section>
  )
}

function transferPercent(item: TransferActivityItem) {
  if (item.total <= 0) return 0
  return Math.max(0, Math.min(100, item.transferred / item.total * 100))
}

function transferRecordSummary(record: TransferRecord) {
  const parts: string[] = []
  if (record.fileCount > 0) parts.push(`${record.fileCount} 个文件`)
  if (record.folderCount > 0) parts.push(`${record.folderCount} 个文件夹`)
  if (record.existingCount > 0) parts.push(`已存在 ${record.existingCount} 项`)
  if (parts.length === 0) return record.isDirectory ? '文件夹处理完成' : '传输完成'
  return parts.join(' · ')
}

function compactPath(rootPath: string, path: string) {
  const root = rootPath.replace(/[\\/]+$/, '')
  const normalizedPath = path.replace(/\\/g, '/')
  const normalizedRoot = root.replace(/\\/g, '/')
  if (normalizedPath === normalizedRoot) return root.split(/[\\/]/).pop() || root
  if (normalizedPath.startsWith(`${normalizedRoot}/`)) return normalizedPath.slice(normalizedRoot.length + 1)
  return path
}

function relativeTransferPath(rootPath: string, path: string) {
  return compactPath(rootPath, path) || path
}

function formatSize(size: number) {
  if (!Number.isFinite(size) || size <= 0) return '0 B'
  if (size < 1024) return `${size} B`
  if (size < 1024 ** 2) return `${(size / 1024).toFixed(size < 10 * 1024 ? 1 : 0)} KB`
  if (size < 1024 ** 3) return `${(size / 1024 ** 2).toFixed(size < 10 * 1024 ** 2 ? 1 : 0)} MB`
  return `${(size / 1024 ** 3).toFixed(1)} GB`
}

function formatTransferSize(size: number) {
  if (!Number.isFinite(size) || size <= 0) return '0 B'
  if (size < 1024) return `${Math.round(size)} B`
  let value: number
  let unit: string
  if (size < 1024 ** 2) {
    value = size / 1024
    unit = 'KB'
  } else if (size < 1024 ** 3) {
    value = size / 1024 ** 2
    unit = 'MB'
  } else {
    value = size / 1024 ** 3
    unit = 'GB'
  }
  return `${value.toFixed(2).replace(/\.?0+$/, '')} ${unit}`
}

function formatTransferSpeed(bytesPerSecond: number) {
  if (!Number.isFinite(bytesPerSecond) || bytesPerSecond <= 0) return '计算中'
  return `${formatSize(Math.round(bytesPerSecond))}/s`
}

function formatHistoryTime(value: string) {
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return '—'
  const now = new Date()
  const sameYear = date.getFullYear() === now.getFullYear()
  return new Intl.DateTimeFormat('zh-CN', {
    ...(sameYear ? {} : { year: '2-digit' }),
    month: 'numeric',
    day: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
  }).format(date)
}

function formatFullDate(value: string) {
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return '时间不可用'
  return new Intl.DateTimeFormat('zh-CN', {
    dateStyle: 'medium',
    timeStyle: 'medium',
  }).format(date)
}
