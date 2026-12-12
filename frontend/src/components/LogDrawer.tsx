import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Button, Drawer, Input, Tag } from 'antd';
import { clearSystemLogs, fetchSystemLogs, type SystemLogEntry } from '../api/client';
import { GlassTabs } from './liquid-glass';
import { Switch } from './liquid-glass/controls/Switch';

interface LogDrawerProps {
  open: boolean;
  onClose: () => void;
  isAdmin: boolean;
}

const LEVEL_STYLES: Record<SystemLogEntry['level'], { tagColor: string; rowClass: string }> = {
  INFO: {
    tagColor: 'blue',
    rowClass: 'border-slate-200 bg-white',
  },
  WARN: {
    tagColor: 'gold',
    rowClass: 'border-amber-200 bg-amber-50/50',
  },
  ERROR: {
    tagColor: 'error',
    rowClass: 'border-rose-200 bg-rose-50/60',
  },
};

export function LogDrawer({ open, onClose, isAdmin }: LogDrawerProps): React.ReactElement {
  const [entries, setEntries] = useState<SystemLogEntry[]>([]);
  const [levelFilter, setLevelFilter] = useState<'ALL' | 'INFO' | 'WARN' | 'ERROR'>('ALL');
  const [keyword, setKeyword] = useState('');
  const [autoRefresh, setAutoRefresh] = useState(true);
  const [loading, setLoading] = useState(false);
  const [clearing, setClearing] = useState(false);
  const [errorMsg, setErrorMsg] = useState<string | null>(null);
  const [copied, setCopied] = useState(false);
  const lastIdRef = useRef<number>(0);
  const listRef = useRef<HTMLDivElement | null>(null);
  const isNearBottomRef = useRef<boolean>(true);
  const inFlightCountRef = useRef<number>(0);
  const clearingRef = useRef<boolean>(false);
  const reqSeqRef = useRef<number>(0);
  const openRef = useRef<boolean>(open);
  openRef.current = open;
  const mountedRef = useRef<boolean>(true);
  const copyTimerRef = useRef<number | null>(null);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      if (copyTimerRef.current !== null) {
        window.clearTimeout(copyTimerRef.current);
        copyTimerRef.current = null;
      }
    };
  }, []);

  const loadLogs = useCallback(async (incremental: boolean) => {
    if (clearingRef.current) return;
    if (incremental && inFlightCountRef.current > 0) return;
    const seq = ++reqSeqRef.current;
    inFlightCountRef.current += 1;
    try {
      if (!incremental) setLoading(true);
      const res = await fetchSystemLogs(incremental ? lastIdRef.current : 0, '', 400);
      if (!mountedRef.current || !openRef.current || seq !== reqSeqRef.current) return;
      setErrorMsg(null);
      // 后端重启后自增 ID 重置为小于 lastIdRef：自动归零并重新全量拉取，避免日志永久停更
      if (incremental && res.last_id < lastIdRef.current) {
        lastIdRef.current = 0;
        const fresh = await fetchSystemLogs(0, '', 400);
        if (!mountedRef.current || !openRef.current || seq !== reqSeqRef.current) return;
        lastIdRef.current = fresh.last_id;
        setEntries(fresh.entries ?? []);
        return;
      }
      if (res.last_id > lastIdRef.current) {
        lastIdRef.current = res.last_id;
      }
      if (!incremental) {
        setEntries(res.entries ?? []);
      } else if (res.entries && res.entries.length > 0) {
        setEntries((prev) => {
          const seen = new Set(prev.map((e) => e.id));
          const merged = [...prev];
          for (const item of res.entries) {
            if (!seen.has(item.id)) merged.push(item);
          }
          return merged.slice(-500);
        });
      }
    } catch (err) {
      if (mountedRef.current && openRef.current && seq === reqSeqRef.current) {
        setErrorMsg(err instanceof Error ? err.message : '读取运行日志失败');
      }
    } finally {
      inFlightCountRef.current = Math.max(0, inFlightCountRef.current - 1);
      if (!incremental && mountedRef.current && seq === reqSeqRef.current) setLoading(false);
    }
  }, []);

  useEffect(() => {
    if (!open) {
      reqSeqRef.current += 1;
      setLoading(false);
      return;
    }
    lastIdRef.current = 0;
    void loadLogs(false);
  }, [open, loadLogs]);

  useEffect(() => {
    if (!open || !autoRefresh) return;
    const timer = window.setInterval(() => {
      void loadLogs(true);
    }, 2500);
    return () => window.clearInterval(timer);
  }, [open, autoRefresh, loadLogs]);

  const errorCount = useMemo(
    () => entries.filter((e) => e.level === 'ERROR').length,
    [entries],
  );

  const filtered = useMemo(() => {
    const q = keyword.trim().toLowerCase();
    return entries.filter((e) => {
      if (levelFilter !== 'ALL' && e.level !== levelFilter) return false;
      if (!q) return true;
      return (
        e.message.toLowerCase().includes(q) ||
        e.source.toLowerCase().includes(q) ||
        (e.detail ?? '').toLowerCase().includes(q)
      );
    });
  }, [entries, levelFilter, keyword]);

  const lastFilteredId = filtered.length > 0 ? filtered[filtered.length - 1].id : 0;

  useEffect(() => {
    // 仅当滚动条处于底部附近时才自动跟随滚底（追踪末尾日志 ID 以避免 500 条上限后长度不变导致停滚）
    if (open && autoRefresh && isNearBottomRef.current && listRef.current) {
      listRef.current.scrollTop = listRef.current.scrollHeight;
    }
  }, [filtered.length, lastFilteredId, open, autoRefresh]);

  const handleCopy = async () => {
    const text = filtered
      .map((e) => `[${e.timestamp}] [${e.level}] [${e.source}] ${e.message}${e.detail ? ` | ${e.detail}` : ''}`)
      .join('\n');
    try {
      await navigator.clipboard.writeText(text);
      if (!mountedRef.current) return;
      setCopied(true);
      if (copyTimerRef.current !== null) {
        window.clearTimeout(copyTimerRef.current);
      }
      copyTimerRef.current = window.setTimeout(() => {
        copyTimerRef.current = null;
        if (mountedRef.current) setCopied(false);
      }, 1800);
    } catch {
      // Clipboard unavailable in some non-HTTPS contexts
    }
  };

  const handleClear = async () => {
    if (!isAdmin || clearingRef.current) return;
    clearingRef.current = true;
    setClearing(true);
    const seq = ++reqSeqRef.current;
    // 清空请求抢占在途刷新序号时同步复位 loading，避免刷新按钮永久卡死
    setLoading(false);
    try {
      const res = await clearSystemLogs();
      if (!mountedRef.current || seq !== reqSeqRef.current) return;
      setErrorMsg(null);
      lastIdRef.current = res.last_id;
      setEntries(res.entries ?? []);
    } catch (err) {
      if (mountedRef.current && seq === reqSeqRef.current) {
        setErrorMsg(err instanceof Error ? err.message : '清空日志失败');
      }
    } finally {
      clearingRef.current = false;
      if (mountedRef.current) setClearing(false);
    }
  };

  return (
    <Drawer
      title="系统运行日志与连接诊断"
      placement="right"
      width={680}
      open={open}
      onClose={onClose}
      destroyOnHidden
      styles={{
        header: {
          background:
            'linear-gradient(90deg, rgba(248, 250, 255, 0.96) 0%, rgba(241, 246, 255, 0.96) 100%)',
          borderBottom: '1px solid rgba(15, 23, 42, 0.08)',
        },
        content: { borderTopLeftRadius: 20, borderBottomLeftRadius: 20, overflow: 'hidden' },
        body: { display: 'flex', flexDirection: 'column', gap: 12, padding: 16 },
      }}
      extra={
        <div className="flex items-center gap-2">
          <Switch
            size="sm"
            checked={autoRefresh}
            onChange={setAutoRefresh}
            label="自动刷新"
          />
          <Button
            size="small"
            onClick={() => void loadLogs(false)}
            loading={loading}
            disabled={clearing}
          >
            刷新
          </Button>
          <Button
            size="small"
            onClick={() => void handleCopy()}
            disabled={filtered.length === 0}
          >
            {copied ? '已复制' : '复制'}
          </Button>
          {isAdmin && (
            <Button
              size="small"
              danger
              loading={clearing}
              onClick={() => void handleClear()}
            >
              清空
            </Button>
          )}
        </div>
      }
    >
      <div className="flex flex-wrap items-center gap-3">
        <GlassTabs<'ALL' | 'INFO' | 'WARN' | 'ERROR'>
          aria-label="日志级别筛选"
          size="sm"
          value={levelFilter}
          onValueChange={setLevelFilter}
          options={[
            { label: `全部 (${entries.length})`, value: 'ALL' },
            { label: 'INFO', value: 'INFO' },
            { label: 'WARN', value: 'WARN' },
            { label: `ERROR (${errorCount})`, value: 'ERROR' },
          ]}
        />
        <Input
          size="small"
          allowClear
          value={keyword}
          onChange={(e) => setKeyword(e.target.value)}
          placeholder="筛选关键词（如 1234、lm、ocr、拒绝）"
          className="min-w-[200px] flex-1"
        />
      </div>

      {errorMsg && (
        <div className="rounded-xl border border-rose-200 bg-rose-50 px-3 py-2 text-xs text-rose-800">
          {errorMsg}
        </div>
      )}

      <div
        ref={listRef}
        data-testid="system-log-list"
        onScroll={(e) => {
          const el = e.currentTarget;
          isNearBottomRef.current = el.scrollHeight - el.scrollTop - el.clientHeight <= 48;
        }}
        className="flex-1 space-y-2 overflow-y-auto rounded-2xl border border-slate-200 bg-slate-50 p-3 font-mono text-xs"
      >
        {filtered.length === 0 ? (
          <div className="py-12 text-center font-sans text-sm text-slate-500">
            暂无符合条件的运行日志
          </div>
        ) : (
          filtered.map((entry) => {
            const st = LEVEL_STYLES[entry.level] ?? LEVEL_STYLES.INFO;
            return (
              <div
                key={entry.id}
                className={`lg-virtual-row rounded-xl border px-3 py-2 transition ${st.rowClass}`}
              >
                <div className="flex flex-wrap items-center gap-1.5">
                  <span className="text-[11px] text-slate-500">{entry.timestamp}</span>
                  <Tag color={st.tagColor} className="!m-0 !rounded-md !text-[11px] !leading-4">
                    {entry.level}
                  </Tag>
                  <Tag className="!m-0 !rounded-md !text-[11px] !leading-4">{entry.source}</Tag>
                  <span className="font-sans text-xs font-medium text-slate-900">
                    {entry.message}
                  </span>
                </div>
                {entry.detail && (
                  <div className="mt-1 break-all whitespace-pre-wrap rounded-lg bg-slate-100/80 px-2.5 py-1.5 text-[11px] text-slate-700">
                    {entry.detail}
                  </div>
                )}
              </div>
            );
          })
        )}
      </div>
    </Drawer>
  );
}
