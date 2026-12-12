import React, { useMemo } from 'react';
import { Select } from 'antd';
import { AssignmentSummary } from '../api/client';
import { PAGE_TITLES, PageId } from '../types';
import { GlassButton } from './liquid-glass';

interface HeaderProps {
  page: PageId;
  assignments: AssignmentSummary[];
  activeId: number | null;
  onSelectAssignment: (assignmentId: number) => void;
  onGoReview: () => void;
  onOpenLogs?: () => void;
  pendingCount: number;
  busy?: boolean;
}

export const Header = React.memo(function Header({
  page,
  assignments,
  activeId,
  onSelectAssignment,
  onGoReview,
  onOpenLogs,
  pendingCount,
  busy = false,
}: HeaderProps): React.ReactElement {
  const assignmentOptions = useMemo(
    () => assignments.map((a) => ({ value: a.id, label: a.title })),
    [assignments],
  );
  return (
    <header className="lg-header-bar sticky top-0 z-20 flex h-16 shrink-0 items-center justify-between gap-4 px-6 backdrop-blur-xl">
      <div className="flex min-w-0 items-center gap-3">
        <h1 className="truncate text-lg font-semibold tracking-tight text-slate-900">
          {PAGE_TITLES[page]}
        </h1>
        {/* 轻量纯 CSS 液态玻璃徽章：视觉与 GlassBadge 一致，但零 60fps 常驻 WebGL2 循环开销 */}
        <span
          aria-hidden="true"
          className="inline-flex h-[22px] shrink-0 items-center justify-center rounded-full border border-white/45 bg-gradient-to-b from-[#5aaeff] to-[#2581f5] px-2.5 text-[11px] font-semibold tracking-wide text-white shadow-[0_1px_0_rgba(255,255,255,0.55)_inset,0_4px_12px_-3px_rgba(50,145,255,0.55)] select-none"
        >
          Glass
        </span>
      </div>

      <div className="flex items-center gap-3">
        {assignments.length > 0 && (
          <div className="flex items-center gap-2">
            <span className="text-sm font-medium text-slate-600">当前任务</span>
            <Select
              aria-label="当前任务"
              className="min-w-[200px]"
              value={activeId ?? undefined}
              disabled={busy}
              onChange={(nextId: number) => onSelectAssignment(nextId)}
              options={assignmentOptions}
              placeholder="请选择任务"
              showSearch
              optionFilterProp="label"
              popupMatchSelectWidth={false}
            />
          </div>
        )}

        {onOpenLogs && (
          <GlassButton size="md" onClick={onOpenLogs} aria-label="运行日志">
            运行日志
          </GlassButton>
        )}

        {page !== 'review' && activeId !== null && (
          <GlassButton
            material="tinted"
            size="md"
            className="bg-[#3291ff] text-white"
            onClick={onGoReview}
          >
            {pendingCount > 0 ? `进入人工复核 (${pendingCount})` : '进入人工复核'}
          </GlassButton>
        )}
      </div>
    </header>
  );
});
