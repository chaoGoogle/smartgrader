import React from 'react';
import { Button, Select } from 'antd';
import { AssignmentSummary } from '../api/client';
import { PAGE_TITLES, PageId } from '../types';

interface HeaderProps {
  page: PageId;
  assignments: AssignmentSummary[];
  activeId: number | null;
  onSelectAssignment: (assignmentId: number) => void;
  onGoReview: () => void;
  pendingCount: number;
}

export function Header({
  page,
  assignments,
  activeId,
  onSelectAssignment,
  onGoReview,
  pendingCount,
}: HeaderProps): React.ReactElement {
  return (
    <header className="sticky top-0 z-10 flex h-16 shrink-0 items-center justify-between gap-4 border-b border-slate-200 bg-white px-6">
      <h1 className="truncate text-lg font-semibold text-slate-900">{PAGE_TITLES[page]}</h1>

      <div className="flex items-center gap-3">
        {assignments.length > 0 && (
          <div className="flex items-center gap-2">
            <span className="text-sm text-slate-500">当前任务</span>
            <Select
              aria-label="当前任务"
              className="min-w-[200px]"
              value={activeId ?? undefined}
              onChange={(nextId: number) => onSelectAssignment(nextId)}
              options={assignments.map((a) => ({ value: a.id, label: a.title }))}
              placeholder="请选择任务"
              showSearch
              optionFilterProp="label"
              popupMatchSelectWidth={false}
            />
          </div>
        )}

        {page !== 'review' && activeId !== null && (
          <Button type="primary" onClick={onGoReview}>
            {pendingCount > 0 ? `进入人工复核 (${pendingCount})` : '进入人工复核'}
          </Button>
        )}
      </div>
    </header>
  );
}
