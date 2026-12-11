import React from 'react';
import { describe, expect, it, vi, beforeEach } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { LogDrawer } from './LogDrawer';
import * as client from '../api/client';

vi.mock('../api/client', async () => {
  const actual = await vi.importActual<typeof import('../api/client')>('../api/client');
  return {
    ...actual,
    fetchSystemLogs: vi.fn(),
    clearSystemLogs: vi.fn(),
  };
});

describe('LogDrawer', () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it('loads logs, filters by keyword, and allows admin to clear', async () => {
    vi.mocked(client.fetchSystemLogs).mockResolvedValue({
      last_id: 2,
      entries: [
        {
          id: 1,
          timestamp: '2026-12-09 12:00:00.000',
          level: 'INFO',
          source: 'server',
          message: 'SmartGrader 服务已启动，本机访问地址: http://127.0.0.1:8000',
        },
        {
          id: 2,
          timestamp: '2026-12-09 12:00:05.000',
          level: 'ERROR',
          source: 'llm',
          message: '大模型连通性测试失败',
          detail: '连接被拒绝（http://127.0.0.1:1234/v1/models）',
        },
      ],
    });
    vi.mocked(client.clearSystemLogs).mockResolvedValue({
      last_id: 3,
      entries: [
        {
          id: 3,
          timestamp: '2026-12-09 12:00:10.000',
          level: 'INFO',
          source: 'server',
          message: '管理员已清空运行日志',
        },
      ],
    });

    render(<LogDrawer open={true} onClose={() => {}} isAdmin={true} />);

    await waitFor(() => {
      expect(screen.getByText(/SmartGrader 服务已启动/)).toBeInTheDocument();
      expect(screen.getByText(/大模型连通性测试失败/)).toBeInTheDocument();
    });

    const searchInput = screen.getByPlaceholderText(/筛选关键词/);
    fireEvent.change(searchInput, { target: { value: '1234' } });

    expect(screen.queryByText(/SmartGrader 服务已启动/)).not.toBeInTheDocument();
    expect(screen.getByText(/大模型连通性测试失败/)).toBeInTheDocument();

    fireEvent.change(searchInput, { target: { value: '' } });
    fireEvent.click(screen.getByRole('button', { name: '清 空' }));

    await waitFor(() => {
      expect(client.clearSystemLogs).toHaveBeenCalledTimes(1);
      expect(screen.getByText('管理员已清空运行日志')).toBeInTheDocument();
    });
  });
});
