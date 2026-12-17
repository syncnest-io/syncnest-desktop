import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'
import { TransfersView, type TransferActivityItem } from './TransfersView'

vi.mock('../../bindings/github.com/syncnest-io/syncnest-desktop/internal/transport', () => ({
  FolderService: {
    ListTransferRecords: vi.fn().mockResolvedValue([]),
    OpenInFileManager: vi.fn().mockResolvedValue(undefined),
    DeleteTransferRecord: vi.fn().mockResolvedValue(undefined),
    ClearTransferRecords: vi.fn().mockResolvedValue(undefined),
  },
}))

const activeItem: TransferActivityItem = {
  id: 'upload-1',
  operationId: 'operation-1',
  rootPath: '/sync',
  path: '/sync/report.txt',
  name: 'report.txt',
  isDirectory: false,
  size: 100,
  direction: 'upload',
  state: 'transferring',
  detail: '正在上传',
  transferred: 50,
  total: 100,
  bytesPerSecond: 10,
}

describe('TransfersView interactions', () => {
  it('reports cancellation when the user removes an active batch item', async () => {
    const user = userEvent.setup()
    const onDelete = vi.fn()

    render(
      <TransfersView
        activeItems={[activeItem]}
        direction="all"
        revision={0}
        onPause={vi.fn()}
        onResume={vi.fn()}
        onDelete={onDelete}
      />,
    )

    await user.click(screen.getByRole('button', { name: '删除传输任务' }))
    expect(onDelete).toHaveBeenCalledWith('operation-1')
  })
})
