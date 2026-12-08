import React from 'react';
import { AssignmentDetail, TeacherProfile } from '../api/client';
import { PageId } from '../types';

interface SidebarProps {
  page: PageId;
  onNavigate: (page: PageId) => void;
  collapsed: boolean;
  onToggleCollapse: () => void;
  detail: AssignmentDetail | null;
  currentUser: TeacherProfile;
}

const NAV_ITEMS: Array<{ id: PageId; label: string; short: string }> = [
  { id: 'overview', label: '任务总览', short: '览' },
  { id: 'rubric', label: '题目与标准', short: '题' },
  { id: 'upload', label: '收图与初评', short: '收' },
  { id: 'review', label: '人工复核', short: '核' },
  { id: 'analytics', label: '学情与导出', short: '析' },
  { id: 'settings', label: '引擎设置', short: '设' },
];

export function Sidebar({
  page,
  onNavigate,
  collapsed,
  onToggleCollapse,
  detail,
  currentUser,
}: SidebarProps): React.ReactElement {
  const pendingCount = detail?.pending_review_count ?? 0;

  const getBadge = (id: PageId): { text: string; tone: 'neutral' | 'amber' | 'emerald' } | null => {
    if (!detail) return null;
    if (id === 'upload' && detail.submitted_count > 0) {
      const label =
        detail.roster_count > 0
          ? `${detail.submitted_count}/${detail.roster_count}`
          : `${detail.submitted_count}`;
      return { text: label, tone: 'neutral' };
    }
    if (id === 'review') {
      if (pendingCount > 0) return { text: `${pendingCount} 待审`, tone: 'amber' };
      if (detail.submitted_count > 0) return { text: '已全审', tone: 'emerald' };
    }
    return null;
  };

  return (
    <aside
      className={`sticky top-0 flex h-screen shrink-0 flex-col border-r border-slate-800 bg-slate-900 text-slate-200 transition-all duration-150 ${
        collapsed ? 'w-16 px-2 py-4' : 'w-56 p-4'
      }`}
    >
      <div className={`mb-5 flex items-center border-b border-slate-800 pb-4 ${collapsed ? 'justify-center' : 'justify-between'}`}>
        <div className="flex items-center gap-2.5 overflow-hidden">
          <div className="grid h-9 w-9 shrink-0 place-items-center rounded-lg bg-indigo-600 text-sm font-bold text-white">
            SG
          </div>
          {!collapsed && (
            <div className="min-w-0">
              <div className="truncate text-sm font-bold text-white">SmartGrader</div>
              <div className="truncate text-xs text-slate-400">手写阅卷工作台</div>
            </div>
          )}
        </div>
        {!collapsed && (
          <button
            type="button"
            onClick={onToggleCollapse}
            title="收起侧边栏"
            aria-label="收起侧边栏"
            className="rounded-md p-1 text-slate-400 hover:bg-slate-800 hover:text-white"
          >
            «
          </button>
        )}
      </div>

      {collapsed && (
        <button
          type="button"
          onClick={onToggleCollapse}
          title="展开侧边栏"
          aria-label="展开侧边栏"
          className="mb-3 rounded-md py-1 text-center text-xs text-slate-400 hover:bg-slate-800 hover:text-white"
        >
          »
        </button>
      )}

      <nav className="flex-1 space-y-1">
        {NAV_ITEMS.map((nav) => {
          const badge = getBadge(nav.id);
          const active = page === nav.id;
          return (
            <button
              key={nav.id}
              type="button"
              title={nav.label}
              onClick={() => onNavigate(nav.id)}
              className={`flex w-full items-center rounded-lg text-left text-sm font-medium transition ${
                collapsed ? 'justify-center px-2 py-2.5' : 'justify-between px-3 py-2.5'
              } ${
                active
                  ? 'bg-indigo-600 text-white shadow-sm'
                  : 'text-slate-300 hover:bg-slate-800 hover:text-white'
              }`}
            >
              <span className="truncate">{collapsed ? nav.short : nav.label}</span>
              {!collapsed && badge && (
                <span
                  className={`ml-2 shrink-0 rounded-full px-2 py-0.5 text-xs font-semibold ${
                    badge.tone === 'amber'
                      ? 'bg-amber-500/20 text-amber-300'
                      : badge.tone === 'emerald'
                        ? 'bg-emerald-500/20 text-emerald-300'
                        : 'bg-slate-700 text-slate-200'
                  }`}
                >
                  {badge.text}
                </span>
              )}
            </button>
          );
        })}
      </nav>

      <div className="mt-auto border-t border-slate-800 pt-3">
        {collapsed ? (
          <div
            title={`${currentUser.display_name} (${currentUser.role === 'admin' ? '系统管理员' : '授课教师'})`}
            className="mx-auto grid h-8 w-8 place-items-center rounded-full bg-slate-800 text-xs font-semibold text-white"
          >
            {currentUser.display_name.slice(0, 1)}
          </div>
        ) : (
          <div className="rounded-lg bg-slate-800/80 px-3 py-2.5">
            <div className="truncate text-sm font-semibold text-white">{currentUser.display_name}</div>
            <div className="text-xs text-slate-400">
              {currentUser.role === 'admin' ? '系统管理员' : '授课教师'}
            </div>
          </div>
        )}
      </div>
    </aside>
  );
}
