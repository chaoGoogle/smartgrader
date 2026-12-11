import React from 'react';
import { Badge } from 'antd';
import { AssignmentDetail, TeacherProfile } from '../api/client';
import { PageId } from '../types';
import { GlassButton } from './liquid-glass';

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

export const Sidebar = React.memo(function Sidebar({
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
      aria-label="主侧边栏"
      className={`lg-sidebar-shell sticky top-0 flex h-screen shrink-0 flex-col rounded-r-3xl text-slate-200 transition-all duration-200 ${
        collapsed ? 'w-16 px-2 py-4' : 'w-60 p-4'
      }`}
    >
      <div className="mb-5 flex items-center border-b border-white/10 pb-4">
        <div className="flex min-w-0 items-center gap-2.5 overflow-hidden">
          <div className="grid h-9 w-9 shrink-0 place-items-center rounded-2xl bg-gradient-to-br from-[#4aa3ff] to-[#2563eb] text-xs font-bold text-white shadow-lg shadow-blue-500/30">
            计组
          </div>
          {!collapsed && (
            <div className="min-w-0">
              <div className="truncate text-sm font-bold tracking-tight text-white">计算机组成与结构</div>
              <div className="truncate text-xs text-slate-300/90">作业批改系统</div>
            </div>
          )}
        </div>
      </div>

      {collapsed && (
        <GlassButton
          size="sm"
          material="clear"
          tint={0.14}
          onClick={onToggleCollapse}
          title="展开侧边栏"
          aria-label="展开侧边栏"
          className="mb-3 w-full !px-0 !text-xs !text-white"
        >
          »
        </GlassButton>
      )}

      <nav aria-label="主导航" className="flex flex-1 flex-col gap-2">
        {NAV_ITEMS.map((nav) => {
          const badge = getBadge(nav.id);
          const active = page === nav.id;
          return (
            <GlassButton
              key={nav.id}
              size="md"
              material={active ? 'tinted' : 'clear'}
              tint={active ? undefined : 0.14}
              title={nav.label}
              aria-current={active ? 'page' : undefined}
              onClick={() => onNavigate(nav.id)}
              className={`w-full rounded-2xl ${
                collapsed ? '!justify-center !px-0' : '!justify-between !px-3.5'
              } ${
                active
                  ? 'bg-[#3291ff] !text-white'
                  : 'border-white/15 bg-white/5 !text-slate-100 hover:!text-white'
              }`}
            >
              <span className="flex w-full items-center justify-between gap-2">
                <span className="truncate">{collapsed ? nav.short : nav.label}</span>
                {!collapsed && badge && (
                  <Badge
                    count={badge.text}
                    style={{
                      backgroundColor:
                        badge.tone === 'amber'
                          ? '#fcd34d'
                          : badge.tone === 'emerald'
                            ? '#a7f3d0'
                            : active
                              ? '#eef6ff'
                              : '#334155',
                      color:
                        badge.tone === 'amber'
                          ? '#020617'
                          : badge.tone === 'emerald'
                            ? '#022c22'
                            : active
                              ? '#1e40af'
                              : '#f1f5f9',
                      boxShadow: 'none',
                      fontWeight: 700,
                    }}
                  />
                )}
              </span>
            </GlassButton>
          );
        })}
      </nav>

      <div className="mt-auto border-t border-white/10 pt-3">
        {collapsed ? (
          <div
            title={`${currentUser.display_name} (${currentUser.role === 'admin' ? '系统管理员' : '授课教师'})`}
            className="mx-auto grid h-9 w-9 place-items-center rounded-full border border-white/15 bg-white/10 text-xs font-semibold text-white"
          >
            {currentUser.display_name.slice(0, 1)}
          </div>
        ) : (
          <div className="flex items-center gap-2">
            <div className="min-w-0 flex-1 rounded-2xl border border-white/10 bg-white/[0.07] px-3 py-2.5">
              <div className="truncate text-sm font-semibold text-white">{currentUser.display_name}</div>
              <div className="text-xs text-slate-300">
                {currentUser.role === 'admin' ? '系统管理员' : '授课教师'}
              </div>
            </div>
            <GlassButton
              size="sm"
              material="clear"
              tint={0.14}
              onClick={onToggleCollapse}
              title="收起侧边栏"
              aria-label="收起侧边栏"
              className="w-8 !px-0 border-white/15 bg-white/5 !text-white"
            >
              «
            </GlassButton>
          </div>
        )}
      </div>
    </aside>
  );
});
