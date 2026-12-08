import React from 'react';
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
            <label htmlFor="active-assignment-select" className="text-sm text-slate-500">
              当前任务
            </label>
            <select
              id="active-assignment-select"
              aria-label="当前任务"
              value={activeId ?? ''}
              onChange={(e) => {
                const nextId = Number(e.target.value);
                if (Number.isFinite(nextId) && nextId > 0) {
                  onSelectAssignment(nextId);
                }
              }}
              className="max-w-xs rounded-lg border border-slate-300 bg-white px-3 py-1.5 text-sm font-medium text-slate-800 focus:border-indigo-500 focus:outline-none focus:ring-1 focus:ring-indigo-500"
            >
              {assignments.map((a) => (
                <option key={a.id} value={a.id}>
                  {a.title}
                </option>
              ))}
            </select>
          </div>
        )}

        {page !== 'review' && activeId !== null && (
          <button
            type="button"
            onClick={onGoReview}
            className="rounded-lg bg-indigo-600 px-3.5 py-1.5 text-sm font-medium text-white hover:bg-indigo-700"
          >
            {pendingCount > 0 ? `进入人工复核 (${pendingCount})` : '进入人工复核'}
          </button>
        )}
      </div>
    </header>
  );
}
