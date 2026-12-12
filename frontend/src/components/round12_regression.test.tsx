import React from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { act, fireEvent, render, renderHook, screen, waitFor } from '@testing-library/react';
import { LogDrawer } from './LogDrawer';
import { useToasts } from './Toast';
import { StartupIntroOverlay } from './StartupIntroOverlay';
import * as client from '../api/client';

vi.mock('../api/client', async () => {
  const actual = await vi.importActual<typeof import('../api/client')>('../api/client');
  return {
    ...actual,
    fetchSystemLogs: vi.fn(),
    clearSystemLogs: vi.fn(),
  };
});

describe('Round 12 component regressions', () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it('LogDrawer discards stale in-flight fetch after clearSystemLogs (#188)', async () => {
    let resolveInitial!: (val: { last_id: number; entries: client.SystemLogEntry[] }) => void;
    const initialPromise = new Promise<{ last_id: number; entries: client.SystemLogEntry[] }>(
      (resolve) => {
        resolveInitial = resolve;
      },
    );
    vi.mocked(client.fetchSystemLogs).mockReturnValueOnce(initialPromise);
    vi.mocked(client.clearSystemLogs).mockResolvedValueOnce({
      last_id: 10,
      entries: [
        {
          id: 10,
          timestamp: '2026-12-11 12:00:00.000',
          level: 'INFO',
          source: 'server',
          message: '日志已清空',
        },
      ],
    });

    render(<LogDrawer open={true} onClose={() => {}} isAdmin={true} />);

    // 在初始加载尚未返回时点击清空，旧请求随后返回不应覆盖已清空的日志
    fireEvent.click(screen.getByRole('button', { name: '清 空' }));

    await waitFor(() => {
      expect(screen.getByText('日志已清空')).toBeInTheDocument();
    });

    await act(async () => {
      resolveInitial({
        last_id: 9,
        entries: [
          {
            id: 9,
            timestamp: '2026-12-11 11:59:00.000',
            level: 'ERROR',
            source: 'llm',
            message: '过期旧日志',
          },
        ],
      });
    });

    expect(screen.queryByText('过期旧日志')).not.toBeInTheDocument();
    expect(screen.getByText('日志已清空')).toBeInTheDocument();
  });

  it('useToasts clears orphaned timers when older toasts are evicted (#189)', () => {
    vi.useFakeTimers();
    const { result } = renderHook(() => useToasts(3000));

    act(() => {
      for (let i = 1; i <= 6; i++) {
        result.current.notify(`msg-${i}`, 'info');
      }
    });

    // 最多保留 4 条：3, 4, 5, 6
    expect(result.current.toasts.map((t) => t.message)).toEqual([
      'msg-3',
      'msg-4',
      'msg-5',
      'msg-6',
    ]);
    // 被挤出的 msg-1 和 msg-2 的定时器应当已被清理，只剩 4 个定时器
    expect(vi.getTimerCount()).toBe(4);
  });

  it('StartupIntroOverlay skip button invokes onFinish at most once (#190)', () => {
    vi.useFakeTimers();
    const onFinish = vi.fn();
    render(<StartupIntroOverlay open={true} onFinish={onFinish} />);

    const skipBtn = screen.getByRole('button', { name: /跳过动画/ });
    fireEvent.click(skipBtn);
    fireEvent.click(skipBtn);
    fireEvent.doubleClick(window);

    act(() => {
      vi.advanceTimersByTime(10000);
    });

    expect(onFinish).toHaveBeenCalledTimes(1);
  });
});
