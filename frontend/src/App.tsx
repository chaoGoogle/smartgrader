import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  AssignmentDetail,
  AssignmentSummary,
  L3CheckItem,
  RuntimeSettings,
  SubmissionDetail,
  TeacherProfile,
  confirmSubmission,
  createSubmission,
  fetchAnalytics,
  fetchAssignmentDetail,
  fetchAssignments,
  fetchCurrentUser,
  fetchReviewQueue,
  fetchSettings,
  loginTeacher,
  logoutTeacher,
  registerTeacher,
  reverseRubricImage,
  saveSettings,
  setUnauthorizedHandler,
  seed408Demo,
  testOcrConnection,
  triggerGrading,
  updateQuestion,
  uploadHomeworkImage,
} from './api/client';
import { clearPrefetchCache, usePrefetchNext } from './hooks/usePrefetchNext';
import { SlimmedImageResult, slimImageBeforeUpload } from './utils/imageSlimmer';

type PageId = 'overview' | 'rubric' | 'upload' | 'review' | 'analytics' | 'settings';
type ReviewMode = 'paper' | 'diagram';

/** 将二进制串中的错位索引渲染为红色高亮片段。 */
function renderHighlightedBits(bits: string, mismatchIndices: number[]): React.ReactNode {
  if (!bits) return <span className="text-slate-400">--</span>;
  const badSet = new Set(mismatchIndices);
  return bits.split('').map((ch, idx) =>
    badSet.has(idx) ? (
      <span key={idx} className="rounded bg-red-100 px-0.5 font-bold text-red-700">
        {ch}
      </span>
    ) : (
      <span key={idx}>{ch}</span>
    ),
  );
}

/** 上传日志自增 id:前插日志行以稳定 id 作 key,避免 index key 复用错位。 */
let uploadLogSeq = 0;

/** SmartGrader v2.3 主工作台应用（严格对齐 6 大页面与 100% 强制人工复核流）。 */
export default function App(): React.ReactElement {
  const [authChecked, setAuthChecked] = useState<boolean>(false);
  const [currentUser, setCurrentUser] = useState<TeacherProfile | null>(null);
  const [authMode, setAuthMode] = useState<'login' | 'register'>('login');
  const [authUsername, setAuthUsername] = useState<string>('');
  const [authDisplayName, setAuthDisplayName] = useState<string>('');
  const [authPassword, setAuthPassword] = useState<string>('');
  const [authError, setAuthError] = useState<string>('');
  const [page, setPage] = useState<PageId>('overview');
  const [assignments, setAssignments] = useState<AssignmentSummary[]>([]);
  const [activeId, setActiveId] = useState<number | null>(null);
  const [detail, setDetail] = useState<AssignmentDetail | null>(null);
  const [reviewQueue, setReviewQueue] = useState<SubmissionDetail[]>([]);
  const [reviewIdx, setReviewIdx] = useState<number>(0);
  const [reviewMode, setReviewMode] = useState<ReviewMode>('paper');
  const [scoreEdits, setScoreEdits] = useState<Record<number, number>>({});
  /** 分数输入字符串草稿：承载 number 框原始输入（允许空串/「1.」等中间态），与数值态 scoreEdits 解耦，杜绝清空即显 0 的拼接错位。 */
  const [scoreDrafts, setScoreDrafts] = useState<Record<number, string>>({});
  const [checklistEdits, setChecklistEdits] = useState<Record<number, L3CheckItem[]>>({});
  const [teacherComment, setTeacherComment] = useState<string>('');
  const [selectedQuestionIdx, setSelectedQuestionIdx] = useState<number>(0);
  const [analytics, setAnalytics] = useState<Awaited<ReturnType<typeof fetchAnalytics>> | null>(null);
  const [runtimeSettings, setRuntimeSettings] = useState<RuntimeSettings | null>(null);
  const [newOcrToken, setNewOcrToken] = useState<string>('');
  const [uploadLogs, setUploadLogs] = useState<Array<{ id: number; name: string; info: string }>>([]);
  const [studentNoInput, setStudentNoInput] = useState<string>('202614');
  const [studentNameInput, setStudentNameInput] = useState<string>('李思远');
  const [statusMsg, setStatusMsg] = useState<string>('');
  const [busy, setBusy] = useState<boolean>(false);

  /** 刷新序号：多次刷新并发在途时（如连点「进入复核」），仅最新一次响应允许落地 state，防后发先至覆盖。 */
  const refreshSeqRef = useRef(0);
  /** 在途刷新 AbortController：刷新批量共享，新请求发起时 abort 旧在途（正确性仍由 seq 守卫兜底）。 */
  const inflightAbortRef = useRef<AbortController | null>(null);

  /** 加载当前任务的完整详情、复核队列与学情统计。 */
  const refreshActiveAssignment = useCallback(async (aid: number) => {
    const seq = ++refreshSeqRef.current;
    inflightAbortRef.current?.abort();
    const controller = new AbortController();
    inflightAbortRef.current = controller;
    try {
      const [d, q, a] = await Promise.all([
        fetchAssignmentDetail(aid, controller.signal),
        fetchReviewQueue(aid, controller.signal),
        fetchAnalytics(aid, controller.signal),
      ]);
      if (seq !== refreshSeqRef.current) return; // 过期响应：已有更新的刷新发起，丢弃避免覆盖
      setDetail(d);
      setReviewQueue(q.items);
      setAnalytics(a);
    } catch (err) {
      if ((err as Error).name === 'AbortError') return; // 被更新刷新中止，非错误
      throw err;
    }
  }, []);

  /** 初始化拉取任务列表与飞桨引擎配置（需已登录）。 */
  const bootstrap = useCallback(async (preferredId?: number | null) => {
    const me = await fetchCurrentUser();
    setCurrentUser(me);
    setAuthChecked(true);
    if (!me) return;
    const [list, cfg] = await Promise.all([fetchAssignments(), fetchSettings()]);
    setAssignments(list);
    setRuntimeSettings(cfg);
    if (list.length > 0) {
      const targetId = preferredId ?? list[0].id;
      setActiveId(targetId);
      await refreshActiveAssignment(targetId);
    }
  }, [refreshActiveAssignment]);

  useEffect(() => {
    setUnauthorizedHandler(() => {
      clearPrefetchCache();
      setCurrentUser(null);
      setStatusMsg('登录状态已过期，请重新登录');
    });
    return () => setUnauthorizedHandler(null);
  }, []);

  useEffect(() => {
    bootstrap().catch((err) => {
      setAuthChecked(true);
      setStatusMsg(`加载失败：${err.message}`);
    });
  }, [bootstrap]);

  /** 提交教师登录或注册表单。 */
  const handleAuthSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    setAuthError('');
    setBusy(true);
    try {
      const res =
        authMode === 'register'
          ? await registerTeacher(authUsername, authDisplayName || authUsername, authPassword)
          : await loginTeacher(authUsername, authPassword);
      setCurrentUser(res.user);
      setAuthPassword('');
      await bootstrap();
    } catch (err) {
      setAuthError((err as Error).message);
    } finally {
      setBusy(false);
    }
  };

  /** 退出登录并清空内存状态。 */
  const handleLogout = async () => {
    try {
      await logoutTeacher();
    } catch (err) {
      // 网络异常时保留登录态并提示，避免未处理的 Promise rejection
      setStatusMsg(`退出登录失败：${(err as Error).message}`);
      return;
    }
    clearPrefetchCache();
    inflightAbortRef.current?.abort(); // 中止旧会话在途刷新，避免落地到重登录后的状态
    setCurrentUser(null);
    setPage('overview');
    setAssignments([]);
    setActiveId(null);
    setDetail(null);
    setReviewQueue([]);
    setReviewIdx(0);
    setReviewMode('paper');
    setScoreEdits({});
    setScoreDrafts({});
    setChecklistEdits({});
    setTeacherComment('');
    setSelectedQuestionIdx(0);
    setAnalytics(null);
    setRuntimeSettings(null);
    setNewOcrToken('');
    setUploadLogs([]);
    setStatusMsg('');
  };

  const currentSub = reviewQueue[reviewIdx] ?? reviewQueue[0] ?? null;

  // 切换当前审阅学生时同步本地分数与 L3 核查清单草稿
  useEffect(() => {
    if (!currentSub) return;
    const nextScores: Record<number, number> = {};
    const nextDrafts: Record<number, string> = {};
    const nextChecks: Record<number, L3CheckItem[]> = {};
    for (const g of currentSub.question_grades) {
      nextScores[g.question_id] = g.final_score;
      nextDrafts[g.question_id] = String(g.final_score);
      if (g.checklist_state_json?.length) {
        nextChecks[g.question_id] = g.checklist_state_json;
      }
    }
    setScoreEdits(nextScores);
    setScoreDrafts(nextDrafts);
    setChecklistEdits(nextChecks);
    setTeacherComment(currentSub.teacher_comment || '');
  }, [currentSub]);

  // 复核台空闲时静默预取后续 2 份的 preview.webp（Prefetch N+2）
  const previewUrls = useMemo(
    () => reviewQueue.map((s) => s.pages[0]?.preview_url),
    [reviewQueue],
  );
  usePrefetchNext(previewUrls, reviewIdx, 2);

  /** 教师确认当前学生终审并自动切至下一份待审作业。 */
  const handleConfirmCurrent = useCallback(async () => {
    if (!currentSub || !activeId) return;
    setBusy(true);
    try {
      const payload = currentSub.question_grades.map((g) => ({
        question_id: g.question_id,
        final_score: scoreEdits[g.question_id] ?? g.final_score,
        checklist_state_json: checklistEdits[g.question_id],
      }));
      await confirmSubmission(currentSub.id, payload, teacherComment);
      const seq = ++refreshSeqRef.current;
      inflightAbortRef.current?.abort();
      const controller = new AbortController();
      inflightAbortRef.current = controller;
      const [d, q, a, list] = await Promise.all([
        fetchAssignmentDetail(activeId, controller.signal),
        fetchReviewQueue(activeId, controller.signal),
        fetchAnalytics(activeId, controller.signal),
        fetchAssignments(controller.signal),
      ]);
      if (seq === refreshSeqRef.current) {
        // 仅最新一次刷新落地，防止并发在途的旧响应覆盖新数据
        setDetail(d);
        setReviewQueue(q.items);
        setAnalytics(a);
        setAssignments(list);
        // 终审后队列会自动将待审卷置顶，精准切到第一份未终审答卷，杜绝漏审下一名学生
        const nextPendingIdx = q.items.findIndex((item) => item.review_status !== 'teacher_confirmed');
        setReviewIdx(nextPendingIdx >= 0 ? nextPendingIdx : 0);
      }
      setStatusMsg(`已完成 ${currentSub.student_name}（${currentSub.student_no}）的人工终审确认。`);
    } catch (err) {
      if ((err as Error).name === 'AbortError') return; // 被更新刷新中止，非错误
      setStatusMsg(`终审提交失败：${(err as Error).message}`);
    } finally {
      setBusy(false);
    }
  }, [activeId, checklistEdits, currentSub, scoreEdits, teacherComment]);

  // 复核台快捷键：Enter 确认终审并下一份（输入框聚焦时不拦截）
  useEffect(() => {
    if (page !== 'review') return;
    const onKeyDown = (e: KeyboardEvent) => {
      const tag = (e.target as HTMLElement | null)?.tagName;
      if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT') return;
      if (e.key === 'Enter' && currentSub && !busy) {
        e.preventDefault();
        void handleConfirmCurrent();
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [busy, currentSub, handleConfirmCurrent, page]);

  /** 一键初始化 408 示例作业任务。 */
  const handleSeedDemo = async () => {
    setBusy(true);
    try {
      const created = await seed408Demo();
      setActiveId(created.id);
      setReviewIdx(0);
      setSelectedQuestionIdx(0);
      setAssignments(await fetchAssignments());
      await refreshActiveAssignment(created.id);
      setStatusMsg('已生成《计算机组成原理》(408) 四题示例任务并完成 L1/L2/L3 初评草案。');
    } catch (err) {
      setStatusMsg(`初始化示例失败：${(err as Error).message}`);
    } finally {
      setBusy(false);
    }
  };

  /** 浏览器端视觉无损瘦身后批量上传并绑定学生提交。 */
  const handleUploadHomework = async (files: File[]) => {
    if (files.length === 0 || !activeId) return;
    setBusy(true);
    try {
      const assetIds: number[] = [];
      const newLogs: Array<{ id: number; name: string; info: string }> = [];
      for (const f of files) {
        const slim: SlimmedImageResult = await slimImageBeforeUpload(f, 2560);
        const uploaded = await uploadHomeworkImage(slim.file);
        assetIds.push(uploaded.asset_id);
        const origMb = (slim.originalSize / 1024 / 1024).toFixed(2);
        const slimKb = (slim.slimmedSize / 1024).toFixed(0);
        newLogs.push({
          id: ++uploadLogSeq,
          name: f.name,
          info: `${origMb}MB → ${slimKb}KB (${slim.mimeType}, 节省 ${slim.savedPercent})${uploaded.deduplicated ? ' · SHA-256 秒传' : ''}`,
        });
      }
      await createSubmission(activeId, studentNoInput, studentNameInput, assetIds);
      await triggerGrading(activeId);
      await refreshActiveAssignment(activeId);
      setAssignments(await fetchAssignments());
      setUploadLogs((prev) => [...newLogs, ...prev]);
      setStatusMsg(`已为 ${studentNameInput} 完成视觉无损上传与飞桨 PaddleOCR-VL 路由初评。`);
    } catch (err) {
      setStatusMsg(`上传或初评失败：${(err as Error).message}`);
    } finally {
      setBusy(false);
    }
  };

  /** 标准参考图上传、AI 反推文字核查清单并立即持久化回写至当前题目。 */
  const handleReverseRubric = async (file: File | null, tier: string) => {
    if (!file || !activeQuestion || !activeId) return;
    setBusy(true);
    try {
      const slim = await slimImageBeforeUpload(file, 2560);
      const res = await reverseRubricImage(tier, slim.file);
      await updateQuestion(activeQuestion.id, {
        order_index: activeQuestion.order_index,
        question_no: activeQuestion.question_no,
        title: activeQuestion.title,
        capability_tier: activeQuestion.capability_tier,
        max_score: activeQuestion.max_score,
        reference_image_id: res.reference_image_id,
        diagram_as_scoring_point: activeQuestion.diagram_as_scoring_point,
        verifier_plugin: res.verifier_plugin ?? activeQuestion.verifier_plugin,
        verifier_params_json:
          Object.keys(res.verifier_params || {}).length > 0
            ? res.verifier_params
            : activeQuestion.verifier_params_json,
        checklist_items_json: res.checklist_items.length > 0 ? res.checklist_items : activeQuestion.checklist_items_json,
        custom_prompt: activeQuestion.custom_prompt,
      });
      await refreshActiveAssignment(activeId);
      setStatusMsg(`已保存标准参考图并更新核查清单：${res.note}（参考图瘦身节省 ${slim.savedPercent}）`);
    } catch (err) {
      setStatusMsg(`标准图反推或保存失败：${(err as Error).message}`);
    } finally {
      setBusy(false);
    }
  };

  /** 切换 L3 核查清单勾选并实时重算本题终审分值。 */
  const toggleL3Check = (questionId: number, itemId: string, maxScore: number) => {
    // 先基于当前渲染快照算好新清单与总分，再分别提交两个 setState（保持 updater 纯净）
    const list = (checklistEdits[questionId] || []).map((item) =>
      item.id === itemId ? { ...item, checked: !item.checked } : item,
    );
    const rawSum = list.reduce((acc, it) => acc + (it.checked ? it.points : 0), 0);
    const sum = Math.min(maxScore, Number(rawSum.toFixed(1)));
    setChecklistEdits((prev) => ({ ...prev, [questionId]: list }));
    setScoreEdits((s) => ({ ...s, [questionId]: sum }));
    setScoreDrafts((s) => ({ ...s, [questionId]: String(sum) }));
  };

  const pendingCount = detail?.pending_review_count ?? 0;
  /** 选中题索引 clamp：题目数收缩（切任务/刷新）时回退末题，消除高亮与 activeQuestion 的错位窗口。 */
  const safeQuestionIdx = detail ? Math.min(selectedQuestionIdx, Math.max(0, detail.questions.length - 1)) : 0;
  const activeQuestion = detail ? (detail.questions[safeQuestionIdx] ?? null) : null;
  const l3Grade = currentSub?.question_grades.find((g) => g.capability_tier === 'L3_CIRCUIT_DRAWING') ?? null;

  if (!authChecked) {
    return <div className="grid min-h-screen place-items-center bg-slate-100 text-sm text-slate-500">正在校验教师登录状态…</div>;
  }

  if (!currentUser) {
    return (
      <div className="grid min-h-screen place-items-center bg-slate-900 p-4">
        <div className="w-full max-w-md rounded-2xl bg-white p-7 shadow-xl">
          <div className="mb-5 flex items-center gap-3">
            <div className="grid h-10 w-10 place-items-center rounded-xl bg-blue-600 text-lg font-extrabold text-white">阅</div>
            <div>
              <h1 className="text-base font-bold text-slate-900">阅卷助手 SmartGrader v2.3</h1>
              <p className="text-xs text-slate-500">多教师租户隔离 · 飞桨 PaddleOCR-VL · 100% 强制人工复核</p>
            </div>
          </div>
          <div className="mb-4 flex gap-2 rounded-lg bg-slate-100 p-1 text-xs font-semibold">
            <button
              type="button"
              onClick={() => { setAuthMode('login'); setAuthError(''); }}
              className={`flex-1 rounded-md py-1.5 ${authMode === 'login' ? 'bg-white text-blue-700 shadow-sm' : 'text-slate-600'}`}
            >
              教师登录
            </button>
            <button
              type="button"
              onClick={() => { setAuthMode('register'); setAuthError(''); }}
              className={`flex-1 rounded-md py-1.5 ${authMode === 'register' ? 'bg-white text-blue-700 shadow-sm' : 'text-slate-600'}`}
            >
              注册账号（首位为管理员）
            </button>
          </div>
          <form onSubmit={handleAuthSubmit} className="space-y-3 text-xs">
            <div>
              <label className="mb-1 block font-semibold text-slate-700">用户名（字母/数字/下划线/@/./-/+）</label>
              <input
                required
                value={authUsername}
                onChange={(e) => setAuthUsername(e.target.value)}
                placeholder="例如：teacher_li"
                className="w-full rounded-lg border border-slate-300 px-3 py-2"
              />
            </div>
            {authMode === 'register' && (
              <div>
                <label className="mb-1 block font-semibold text-slate-700">教师姓名</label>
                <input
                  required
                  value={authDisplayName}
                  onChange={(e) => setAuthDisplayName(e.target.value)}
                  placeholder="例如：李老师"
                  className="w-full rounded-lg border border-slate-300 px-3 py-2"
                />
              </div>
            )}
            <div>
              <label className="mb-1 block font-semibold text-slate-700">密码（至少 8 位）</label>
              <input
                required
                type="password"
                minLength={8}
                value={authPassword}
                onChange={(e) => setAuthPassword(e.target.value)}
                className="w-full rounded-lg border border-slate-300 px-3 py-2"
              />
            </div>
            {authError && <div className="rounded-lg bg-red-50 px-3 py-2 text-red-700">{authError}</div>}
            <button
              type="submit"
              disabled={busy}
              className="w-full rounded-lg bg-blue-600 py-2.5 text-sm font-bold text-white hover:bg-blue-700 disabled:opacity-50"
            >
              {authMode === 'register' ? '注册并进入工作台' : '登录工作台'}
            </button>
          </form>
        </div>
      </div>
    );
  }

  return (
    <div className="grid min-h-screen grid-cols-[248px_1fr] bg-slate-100 text-slate-900">
      {/* 左侧导航栏 */}
      <aside className="sticky top-0 flex h-screen flex-col bg-slate-900 p-4 text-slate-200">
        <div className="mb-4 flex items-center gap-3 border-b border-slate-700/60 pb-4">
          <div className="grid h-9 w-9 place-items-center rounded-xl bg-blue-600 text-base font-extrabold text-white shadow">
            阅
          </div>
          <div>
            <div className="text-sm font-bold text-white">阅卷助手 SmartGrader</div>
            <div className="text-[11px] text-slate-400">v2.3 · L1/L2/L3 分级批改</div>
          </div>
        </div>

        <div className="px-2 py-1 text-[11px] font-semibold text-slate-500">教师批改主流程</div>
        {[
          { id: 'overview', label: '任务总览' },
          { id: 'rubric', label: '逐题评价标准', badge: '图+文' },
          { id: 'upload', label: '批量收图与初评', badge: detail ? `${detail.submitted_count}/${detail.roster_count}` : undefined },
          { id: 'review', label: '全量人工复核台', badge: pendingCount > 0 ? `${pendingCount} 待审` : '已全审' },
          { id: 'analytics', label: '学情与成绩签发' },
          { id: 'settings', label: 'L1/L2/L3 引擎设置' },
        ].map((nav) => (
          <button
            key={nav.id}
            onClick={() => setPage(nav.id as PageId)}
            className={`mb-1 flex w-full items-center justify-between rounded-lg px-3 py-2.5 text-left text-sm font-medium transition ${
              page === nav.id ? 'bg-blue-600 text-white' : 'text-slate-300 hover:bg-slate-800 hover:text-white'
            }`}
          >
            <span>{nav.label}</span>
            {nav.badge && (
              <span className="rounded-full bg-amber-500/20 px-2 py-0.5 text-[11px] font-bold text-amber-300">
                {nav.badge}
              </span>
            )}
          </button>
        ))}

        <div className="mt-auto mb-2 flex items-center justify-between rounded-xl border border-slate-700 bg-slate-800/80 px-3 py-2 text-xs">
          <div>
            <div className="font-bold text-white">{currentUser.display_name}</div>
            <div className="text-[11px] text-slate-400">{currentUser.role === 'admin' ? '系统管理员' : '授课教师'}</div>
          </div>
          <button onClick={handleLogout} className="rounded bg-slate-700 px-2 py-1 text-[11px] text-slate-200 hover:bg-slate-600">
            退出
          </button>
        </div>
        <div className="rounded-xl border border-blue-500/30 bg-slate-800/90 p-3 text-xs leading-relaxed text-slate-300">
          <div className="mb-1 font-bold text-blue-300">v2.3 诚实边界与硬约束</div>
          <div>• L1 简答/图框：AI 高可靠初评</div>
          <div>• L2 竖式：代码确定性逐位验算</div>
          <div>• L3 电路画图：双图并排+清单快批</div>
          <div className="font-semibold text-amber-300">• 100% 强制人工复核，不可省略</div>
        </div>
      </aside>

      {/* 右侧主内容区 */}
      <div className="flex min-w-0 flex-col">
        <header className="sticky top-0 z-10 flex h-16 items-center justify-between border-b border-slate-200 bg-white px-6">
          <div>
            <h1 className="text-lg font-bold text-slate-900">
              {page === 'overview' && '任务总览'}
              {page === 'rubric' && '逐题评价标准设计'}
              {page === 'upload' && '批量收图与无损瘦身初评'}
              {page === 'review' && '全量人工复核台'}
              {page === 'analytics' && '学情诊断与成绩签发'}
              {page === 'settings' && 'L1/L2/L3 引擎与飞桨产线设置'}
            </h1>
            <div className="text-xs text-slate-500">
              飞桨 PaddleOCR-VL 官方 /layout-parsing 接入 · Python 确定性验算 · 100% 人工终审锁定
            </div>
          </div>
          <div className="flex items-center gap-2">
            <button
              onClick={handleSeedDemo}
              disabled={busy}
              className="rounded-lg border border-slate-300 bg-white px-3 py-1.5 text-xs font-semibold text-slate-700 hover:bg-slate-50 disabled:opacity-50"
            >
              + 生成 408 示例任务
            </button>
            <button
              onClick={() => setPage('review')}
              className="rounded-lg bg-blue-600 px-3.5 py-1.5 text-xs font-semibold text-white hover:bg-blue-700"
            >
              进入全量人工复核台
            </button>
          </div>
        </header>

        <main className="mx-auto w-full max-w-7xl p-6">
          {statusMsg && (
            <div className="mb-4 flex items-center justify-between rounded-xl border border-blue-200 bg-blue-50 px-4 py-2.5 text-xs text-blue-800">
              <span>{statusMsg}</span>
              <button onClick={() => setStatusMsg('')} className="font-bold text-blue-600">
                关闭
              </button>
            </div>
          )}

          {/* 页面 1：任务总览 */}
          {page === 'overview' && (
            <div className="space-y-4">
              {detail && (
                <div className="flex items-center justify-between rounded-xl border border-amber-300 bg-amber-50 px-4 py-3 text-sm text-amber-900">
                  <div>
                    <strong>强制复核门禁：</strong>「{detail.title}」已收 {detail.submitted_count} 份，
                    已终审 <strong>{detail.confirmed_count} 份</strong>，尚余{' '}
                    <strong>{detail.pending_review_count} 份</strong> 待教师人工复核。
                  </div>
                  <button
                    onClick={() => setPage('review')}
                    className="rounded-lg bg-blue-600 px-3 py-1.5 text-xs font-semibold text-white"
                  >
                    继续复核 →
                  </button>
                </div>
              )}

              <div className="grid grid-cols-3 gap-4">
                <div className="rounded-xl border border-blue-200 bg-blue-50/50 p-4">
                  <div className="font-bold text-blue-900">L1 · 高可靠自动初评</div>
                  <p className="mt-1 text-xs text-slate-600">CISC/RISC 对比维度矩阵 + 防跑题校验；Cache 三格地址框与算式融合验算。</p>
                </div>
                <div className="rounded-xl border border-purple-200 bg-purple-50/50 p-4">
                  <div className="font-bold text-purple-900">L2 · 飞桨转写 + 代码确定性验算</div>
                  <p className="mt-1 text-xs text-slate-600">原码/补码一位乘竖式由确定性代码逐位算精确值，精准标红错位并支持连带免扣。</p>
                </div>
                <div className="rounded-xl border border-amber-200 bg-amber-50/50 p-4">
                  <div className="font-bold text-amber-900">L3 · 器件预检 + 双图清单快批</div>
                  <p className="mt-1 text-xs text-slate-600">图 3.13 手绘电路图自动裁切并与标准图并排展示，教师勾选 5 项清单 3 秒定分。</p>
                </div>
              </div>

              <div className="rounded-xl border border-slate-200 bg-white p-5">
                <div className="mb-3 flex items-center justify-between">
                  <h2 className="text-sm font-bold">作业批改任务列表</h2>
                  <span className="text-xs text-slate-500">点击任务可切换当前工作区上下文</span>
                </div>
                {assignments.length === 0 ? (
                  <div className="py-8 text-center text-sm text-slate-500">
                    暂无任务，请点击右上角「+ 生成 408 示例任务」立即体验完整 L1/L2/L3 流程。
                  </div>
                ) : (
                  <table className="w-full text-left text-xs">
                    <thead>
                      <tr className="border-b bg-slate-50 text-slate-500">
                        <th className="p-2.5">作业名称</th>
                        <th className="p-2.5">已收/花名册</th>
                        <th className="p-2.5">人工终审进度 (100%必审)</th>
                        <th className="p-2.5">签发状态</th>
                        <th className="p-2.5">操作</th>
                      </tr>
                    </thead>
                    <tbody>
                      {assignments.map((a) => (
                        <tr key={a.id} className="border-b last:border-none">
                          <td className="p-2.5 font-semibold">{a.title}</td>
                          <td className="p-2.5">{a.submitted_count} / {a.roster_count} 份</td>
                          <td className="p-2.5">{a.confirmed_count} / {a.submitted_count} 份</td>
                          <td className="p-2.5">
                            {a.can_publish_official ? (
                              <span className="rounded-full bg-green-100 px-2.5 py-0.5 font-semibold text-green-700">已解锁正式签发</span>
                            ) : (
                              <span className="rounded-full bg-amber-100 px-2.5 py-0.5 font-semibold text-amber-800">{a.pending_review_count} 份待复核</span>
                            )}
                          </td>
                          <td className="p-2.5">
                            <button
                              onClick={async () => {
                                setActiveId(a.id);
                                setReviewIdx(0);
                                setSelectedQuestionIdx(0);
                                await refreshActiveAssignment(a.id);
                                setPage('review');
                              }}
                              className="rounded bg-blue-600 px-2.5 py-1 font-semibold text-white"
                            >
                              进入复核
                            </button>
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                )}
              </div>
            </div>
          )}

          {/* 页面 2：逐题评价标准 */}
          {page === 'rubric' && detail && (
            <div className="grid grid-cols-[280px_1fr] gap-5">
              <div className="rounded-xl border border-slate-200 bg-white p-4">
                <h2 className="mb-3 text-sm font-bold">逐题标准目录 ({detail.questions.length})</h2>
                <div className="space-y-2">
                  {detail.questions.map((q, idx) => (
                    <button
                      key={q.id}
                      onClick={() => setSelectedQuestionIdx(idx)}
                      className={`w-full rounded-lg border p-3 text-left text-xs transition ${
                        idx === safeQuestionIdx
                          ? 'border-blue-600 bg-blue-50'
                          : 'border-slate-200 hover:bg-slate-50'
                      }`}
                    >
                      <div className="flex justify-between font-bold">
                        <span>{q.question_no}</span>
                        <span className="text-blue-700">{q.max_score}分</span>
                      </div>
                      <div className="mt-1 text-slate-600">{q.title}</div>
                      <div className="mt-1 text-[11px] text-slate-400">{q.capability_tier}</div>
                    </button>
                  ))}
                </div>
              </div>

              {activeQuestion && (
                <div className="rounded-xl border border-slate-200 bg-white p-5">
                  <div className="mb-4 flex items-center justify-between">
                    <div>
                      <h2 className="text-base font-bold">
                        {activeQuestion.question_no} · {activeQuestion.title}
                      </h2>
                      <div className="text-xs text-slate-500">
                        能力分级：{activeQuestion.capability_tier} · 验算插件：{activeQuestion.verifier_plugin || '语义/清单核查'}
                      </div>
                    </div>
                    <label className="cursor-pointer rounded-lg bg-blue-50 px-3 py-1.5 text-xs font-semibold text-blue-700 hover:bg-blue-100">
                      上传 PPT/教材标准图自动反推清单
                      <input
                        type="file"
                        accept="image/*"
                        className="hidden"
                        onChange={(e) => {
                          // 同步取出所选文件并重置 value，保证重复选择同一文件仍能触发 change
                          const picked = e.target.files?.[0] ?? null;
                          e.target.value = '';
                          void handleReverseRubric(picked, activeQuestion.capability_tier);
                        }}
                      />
                    </label>
                  </div>

                  {activeQuestion.reference_image_url && (
                    <div className="mb-4 rounded-lg border border-slate-200 bg-slate-50 p-3">
                      <div className="mb-1.5 text-xs font-semibold text-slate-600">已绑定标准参考图（L3 双图对照与反推基准）</div>
                      <img
                        src={activeQuestion.reference_image_url}
                        alt="本题标准参考图"
                        className="max-h-60 rounded border border-slate-200 object-contain"
                      />
                    </div>
                  )}

                  <div className="space-y-2">
                    {activeQuestion.checklist_items_json.map((item) => (
                      <div key={item.id} className="grid grid-cols-[1.2fr_2.4fr_70px_90px] items-center gap-2 rounded-lg border border-slate-200 bg-slate-50 p-2.5 text-xs">
                        <span className="font-semibold">{item.label}</span>
                        <span className="text-slate-600">{item.desc}</span>
                        <span className="font-bold text-blue-700">{item.points} 分</span>
                        <span className="rounded-full bg-slate-200 px-2 py-0.5 text-center text-[11px]">{item.mode}</span>
                      </div>
                    ))}
                  </div>
                </div>
              )}
            </div>
          )}

          {/* 页面 3：批量收图与无损瘦身初评 */}
          {page === 'upload' && detail && (
            <div className="space-y-5">
              <div className="rounded-xl border-2 border-dashed border-blue-300 bg-blue-50/40 p-6 text-center">
                <div className="text-base font-bold">上传前视觉无损瘦身（长边 ≤ 2560px WebP Q92 · SHA-256 秒传）</div>
                <p className="mt-1 text-xs text-slate-600">
                  前端自动 EXIF 旋正并压缩 85%+ 体积，后端 pyvips 派生三档图并调用飞桨 PaddleOCR-VL 自动路由至 L1/L2/L3 引擎
                </p>
                <div className="mt-4 flex flex-wrap items-center justify-center gap-2">
                  <input
                    value={studentNoInput}
                    onChange={(e) => setStudentNoInput(e.target.value)}
                    placeholder="学号"
                    className="w-28 rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 text-xs"
                  />
                  <input
                    value={studentNameInput}
                    onChange={(e) => setStudentNameInput(e.target.value)}
                    placeholder="姓名"
                    className="w-28 rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 text-xs"
                  />
                  <label className="cursor-pointer rounded-lg bg-blue-600 px-4 py-1.5 text-xs font-semibold text-white hover:bg-blue-700">
                    选择手写作业照片上传并初评
                    <input
                      type="file"
                      accept="image/*"
                      multiple
                      className="hidden"
                      onChange={(e) => {
                        // 同步取出所选文件并重置 value，保证重复选择同一文件仍能触发 change
                        const picked = Array.from(e.target.files ?? []);
                        e.target.value = '';
                        void handleUploadHomework(picked);
                      }}
                    />
                  </label>
                </div>
              </div>

              {uploadLogs.length > 0 && (
                <div className="rounded-xl border border-slate-200 bg-white p-4">
                  <h3 className="mb-2 text-sm font-bold">最新上传瘦身与秒传记录</h3>
                  <div className="space-y-1.5 text-xs">
                    {uploadLogs.map((log) => (
                      <div key={log.id} className="flex justify-between rounded bg-slate-50 px-3 py-1.5">
                        <span className="font-semibold">{log.name}</span>
                        <span className="font-mono text-green-700">{log.info}</span>
                      </div>
                    ))}
                  </div>
                </div>
              )}

              <div className="rounded-xl border border-slate-200 bg-white p-4">
                <h3 className="mb-2 text-sm font-bold">花名册缺交名单（缺交 {detail.missing_students.length} 人）</h3>
                <div className="flex flex-wrap gap-2 text-xs">
                  {detail.missing_students.map((m) => (
                    <span key={m.student_no} className="rounded-lg border border-red-200 bg-red-50 px-3 py-1 text-red-700">
                      {m.student_name} ({m.student_no})
                    </span>
                  ))}
                </div>
              </div>
            </div>
          )}

          {/* 页面 4：全量人工复核台（视图 A 整卷+L2逐位Diff / 视图 B L3双图清单快批） */}
          {page === 'review' && (
            <div className="space-y-4">
              <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-slate-200 bg-white px-4 py-3">
                <div className="flex items-center gap-3">
                  <span className="text-xs font-bold">
                    终审进度：{detail?.confirmed_count ?? 0} / {detail?.submitted_count ?? 0} 份（100% 不可省略）
                  </span>
                  <button
                    onClick={() => setReviewMode('paper')}
                    className={`rounded-lg px-3 py-1 text-xs font-semibold ${
                      reviewMode === 'paper' ? 'bg-blue-600 text-white' : 'bg-slate-100 text-slate-700'
                    }`}
                  >
                    整卷复核（含 L2 竖式逐位验算）
                  </button>
                  <button
                    onClick={() => setReviewMode('diagram')}
                    className={`rounded-lg px-3 py-1 text-xs font-semibold ${
                      reviewMode === 'diagram' ? 'bg-blue-600 text-white' : 'bg-slate-100 text-slate-700'
                    }`}
                  >
                    L3 画图题：双图对照清单快批
                  </button>
                </div>
                <span className="text-xs text-slate-500">快捷键：Enter 确认终审并切下一份</span>
              </div>

              {!currentSub ? (
                <div className="rounded-xl border border-slate-200 bg-white p-8 text-center text-sm text-slate-500">
                  暂无待复核答卷，请先生成示例任务或上传学生手写照片。
                </div>
              ) : reviewMode === 'paper' ? (
                <div className="grid grid-cols-[210px_1fr_1.15fr] gap-4">
                  {/* 左侧队列 */}
                  <div className="rounded-xl border border-slate-200 bg-white p-3">
                    <div className="mb-2 text-xs font-bold text-slate-600">复核队列（疑难置顶）</div>
                    <div className="space-y-2">
                      {reviewQueue.map((s, idx) => (
                        <button
                          key={s.id}
                          onClick={() => setReviewIdx(idx)}
                          className={`w-full rounded-lg border p-2.5 text-left text-xs ${
                            idx === reviewIdx ? 'border-blue-600 bg-blue-50' : 'border-slate-200'
                          }`}
                        >
                          <div className="flex justify-between font-bold">
                            <span>{s.student_name}</span>
                            <span>{s.review_status === 'teacher_confirmed' ? `终审 ${s.final_total}` : `草案 ${s.ai_draft_total}`}</span>
                          </div>
                          <div className="mt-0.5 text-[11px] text-slate-500">{s.priority_tags[0] || s.student_no}</div>
                        </button>
                      ))}
                    </div>
                  </div>

                  {/* 中栏原图/提取内容 */}
                  <div className="rounded-xl border border-slate-200 bg-white p-4">
                    <div className="mb-2 flex items-center justify-between">
                      <h3 className="text-sm font-bold">{currentSub.student_name} ({currentSub.student_no})</h3>
                      <span className="text-xs text-slate-500">已启用 Prefetch N+2 预取</span>
                    </div>
                    {currentSub.pages[0]?.preview_url ? (
                      <img
                        src={currentSub.pages[0].preview_url}
                        alt="学生手写原图"
                        className="mb-3 w-full rounded-lg border border-slate-200"
                      />
                    ) : (
                      <div className="mb-3 rounded-lg bg-slate-900 p-4 font-mono text-xs leading-relaxed text-slate-200">
                        <div className="mb-2 font-sans text-xs font-bold text-amber-300">飞桨 PaddleOCR-VL 结构化抄录原文</div>
                        {currentSub.question_grades.map((g) => (
                          <div key={g.id} className="mb-2 border-b border-slate-700 pb-2 last:border-none">
                            <div className="font-bold text-blue-300">{g.question_no}</div>
                            <pre className="whitespace-pre-wrap text-[11px]">{g.extracted_content_json.ocr_text}</pre>
                          </div>
                        ))}
                      </div>
                    )}
                  </div>

                  {/* 右栏逐题终审与 L2 逐位程序验算表 */}
                  <div className="rounded-xl border border-slate-200 bg-white p-4">
                    <div className="space-y-3">
                      {currentSub.question_grades.map((g) => (
                        <div
                          key={g.id}
                          className={`rounded-lg border p-3 ${
                            g.needs_attention ? 'border-amber-300 bg-amber-50/50' : 'border-slate-200 bg-slate-50'
                          }`}
                        >
                          <div className="flex items-center justify-between">
                            <span className="text-xs font-bold">
                              {g.question_no} · {g.question_title}
                            </span>
                            <div className="flex items-center gap-1 text-xs font-bold text-blue-700">
                              <input
                                type="number"
                                min={0}
                                max={g.max_score}
                                step="0.5"
                                value={scoreDrafts[g.question_id] ?? String(g.final_score)}
                                onChange={(e) => {
                                  const draft = e.target.value; // 原始串允许为空/「1.」等中间态
                                  setScoreDrafts((prev) => ({ ...prev, [g.question_id]: draft }));
                                  const raw = Number(draft);
                                  const clamped = draft !== '' && Number.isFinite(raw) ? Math.min(g.max_score, Math.max(0, raw)) : 0;
                                  setScoreEdits((prev) => ({ ...prev, [g.question_id]: clamped }));
                                }}
                                className="w-14 rounded border border-slate-300 bg-white px-1.5 py-0.5 text-center"
                              />
                              <span>/ {g.max_score}</span>
                            </div>
                          </div>
                          <div className="mt-1 text-xs text-slate-600">{g.feedback}</div>

                          {/* L2 二进制竖式逐位程序验算 Diff 表格 */}
                          {g.verifier_diff_json?.step_diffs && (
                            <table className="mt-2 w-full border-collapse rounded border border-amber-200 bg-white font-mono text-[11px]">
                              <thead>
                                <tr className="bg-amber-100/70 text-amber-900">
                                  <th className="p-1 text-left">轮次</th>
                                  <th className="p-1 text-left">操作</th>
                                  <th className="p-1 text-left">学生右移部分积</th>
                                  <th className="p-1 text-left">标准精确值</th>
                                  <th className="p-1 text-left">判定</th>
                                </tr>
                              </thead>
                              <tbody>
                                {g.verifier_diff_json.step_diffs.map((st) => (
                                  <tr key={st.step} className={st.status === 'independent_error' ? 'bg-red-50' : ''}>
                                    <td className="p-1">第{st.step}轮</td>
                                    <td className="p-1">{st.operation}</td>
                                    <td className="p-1">
                                      {renderHighlightedBits(st.student_shifted_p, st.mismatch_indices)} | {st.student_shifted_q}
                                    </td>
                                    <td className="p-1">
                                      {st.expected_shifted_p} | {st.expected_shifted_q}
                                    </td>
                                    <td className="p-1 font-sans">
                                      {st.status === 'exact_match' && <span className="text-green-700">✓ 准确</span>}
                                      {st.status === 'carry_over_exempt' && (
                                        <span className="rounded bg-blue-100 px-1.5 py-0.5 text-blue-700">连带免扣</span>
                                      )}
                                      {st.status === 'independent_error' && (
                                        <span className="rounded bg-red-100 px-1.5 py-0.5 font-bold text-red-700">
                                          错位 -{st.deducted_points}
                                        </span>
                                      )}
                                    </td>
                                  </tr>
                                ))}
                              </tbody>
                            </table>
                          )}
                        </div>
                      ))}
                    </div>

                    <div className="mt-3">
                      <label className="mb-1 block text-xs font-semibold text-slate-600">教师终审评语（随成绩单导出）</label>
                      <textarea
                        rows={2}
                        maxLength={2000}
                        value={teacherComment}
                        onChange={(e) => setTeacherComment(e.target.value)}
                        placeholder="可选：填写针对该生的订正建议或加减分说明…"
                        className="w-full rounded-lg border border-slate-300 px-2.5 py-1.5 text-xs"
                      />
                    </div>

                    <div className="mt-3 flex items-center justify-between border-t pt-3">
                      <div className="text-sm">
                        终审总分：
                        <strong className="text-lg text-blue-700">
                          {Number(Object.values(scoreEdits).reduce((a, b) => a + b, 0).toFixed(1))}
                        </strong>{' '}
                        / {detail?.total_score ?? 100}
                      </div>
                      <button
                        onClick={handleConfirmCurrent}
                        disabled={busy}
                        className="rounded-lg bg-green-600 px-4 py-2 text-xs font-bold text-white hover:bg-green-700 disabled:opacity-50"
                      >
                        ✓ 确认终审并下一份 (Enter)
                      </button>
                    </div>
                  </div>
                </div>
              ) : (
                /* 视图 B：L3 画图题双图对照与 5 项清单快批 */
                <div className="grid grid-cols-[1fr_1fr_360px] gap-4">
                  <div className="rounded-xl border border-slate-200 bg-white p-4">
                    <h3 className="mb-2 text-sm font-bold">标准参考图（教材图 3.13）</h3>
                    {l3Grade?.reference_image_url ? (
                      <img src={l3Grade.reference_image_url} alt="标准参考图" className="w-full rounded border" />
                    ) : (
                      <div className="rounded-lg border border-dashed border-slate-300 bg-slate-50 p-6 text-center text-xs text-slate-500">
                        8 片 16K×4 位 RAM 组成 64K×8 位存储器（2/4 译码器接 A15/A14，4 组 /CS，A0~A13 与 /WE 全并联，D0~D7 高低 4 位分接）
                      </div>
                    )}
                  </div>

                  <div className="rounded-xl border border-slate-200 bg-white p-4">
                    <h3 className="mb-2 text-sm font-bold">学生手绘图 · {currentSub.student_name}（自动裁切放大）</h3>
                    {l3Grade?.cropped_diagram_url ? (
                      <img src={l3Grade.cropped_diagram_url} alt="学生手绘图" className="w-full rounded border" />
                    ) : (
                      <div className="rounded-lg bg-slate-900 p-4 text-xs text-slate-200">
                        {l3Grade?.extracted_content_json.ocr_text || '暂无裁切图像'}
                      </div>
                    )}
                  </div>

                  <div className="rounded-xl border border-slate-200 bg-white p-4">
                    <h3 className="mb-2 text-sm font-bold">L3 核查清单快批（勾选项实时累加）</h3>
                    <div className="space-y-2">
                      {l3Grade &&
                        (checklistEdits[l3Grade.question_id] || []).map((item) => (
                          <label
                            key={item.id}
                            className={`flex cursor-pointer items-start gap-2 rounded-lg border p-2.5 text-xs ${
                              item.checked ? 'border-green-300 bg-green-50/50' : 'border-amber-300 bg-amber-50/50'
                            }`}
                          >
                            <input
                              type="checkbox"
                              checked={item.checked}
                              onChange={() => toggleL3Check(l3Grade.question_id, item.id, l3Grade.max_score)}
                              className="mt-0.5"
                            />
                            <div className="flex-1">
                              <div className="flex justify-between font-bold">
                                <span>{item.label}</span>
                                <span className="text-blue-700">+{item.points}</span>
                              </div>
                              <div className="text-[11px] text-slate-600">{item.reason || item.desc}</div>
                            </div>
                          </label>
                        ))}
                    </div>
                    {l3Grade && (
                      <div className="mt-4 flex items-center justify-between border-t pt-3">
                        <span className="text-sm font-bold">
                          本题得分：{scoreEdits[l3Grade.question_id] ?? l3Grade.final_score} / {l3Grade.max_score}
                        </span>
                        <button
                          onClick={() => setReviewMode('paper')}
                          className="rounded-lg bg-green-600 px-3 py-1.5 text-xs font-bold text-white"
                        >
                          确认并返回整卷 →
                        </button>
                      </div>
                    )}
                  </div>
                </div>
              )}
            </div>
          )}

          {/* 页面 5：学情诊断与成绩签发 */}
          {page === 'analytics' && analytics && (
            <div className="space-y-4">
              <div className="flex items-center justify-between rounded-xl border border-amber-300 bg-amber-50 px-4 py-3 text-sm text-amber-900">
                <div>
                  {analytics.summary.can_publish_official
                    ? '全班 100% 人工终审已完成，已自动解锁正式双 Sheet Excel 成绩单签发！'
                    : `正式成绩签发门禁已锁定：尚余 ${analytics.summary.pending_review_count} 份未完成人工复核。`}
                </div>
                <div className="flex gap-2">
                  <a
                    href={`/api/assignments/${analytics.summary.id}/export?official=false`}
                    className="rounded-lg border border-slate-300 bg-white px-3 py-1.5 text-xs font-semibold text-slate-700"
                  >
                    导出草案预览 (.xlsx)
                  </a>
                  {analytics.summary.can_publish_official ? (
                    <a
                      href={`/api/assignments/${analytics.summary.id}/export?official=true`}
                      className="rounded-lg bg-green-600 px-3 py-1.5 text-xs font-semibold text-white"
                    >
                      签发正式成绩单 (.xlsx)
                    </a>
                  ) : (
                    <button
                      disabled
                      className="cursor-not-allowed rounded-lg bg-blue-600/40 px-3 py-1.5 text-xs font-semibold text-white"
                    >
                      签发正式成绩单（待全审解锁）
                    </button>
                  )}
                </div>
              </div>

              <div className="rounded-xl border border-slate-200 bg-white p-5">
                <h2 className="mb-3 text-sm font-bold">逐题得分率与课堂讲评提纲</h2>
                <table className="w-full text-left text-xs">
                  <thead>
                    <tr className="border-b bg-slate-50 text-slate-500">
                      <th className="p-2">题号</th>
                      <th className="p-2">题目与能力分级</th>
                      <th className="p-2">平均分 / 满分</th>
                      <th className="p-2">得分率</th>
                      <th className="p-2">讲评建议</th>
                    </tr>
                  </thead>
                  <tbody>
                    {analytics.question_stats.map((qs) => (
                      <tr key={qs.question_id} className="border-b last:border-none">
                        <td className="p-2 font-bold">{qs.question_no}</td>
                        <td className="p-2">{qs.title} ({qs.capability_tier})</td>
                        <td className="p-2">{qs.avg_score} / {qs.max_score}</td>
                        <td className="p-2 font-bold text-blue-700">{qs.score_rate_pct}%</td>
                        <td className="p-2">{qs.advice}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            </div>
          )}

          {/* 页面 6：L1/L2/L3 引擎与飞桨 PaddleOCR-VL 设置 */}
          {page === 'settings' && runtimeSettings && (
            <div className="grid grid-cols-2 gap-5">
              <div className="rounded-xl border border-slate-200 bg-white p-5">
                <h2 className="mb-3 text-sm font-bold">内置确定性验算插件（L2 · {runtimeSettings.verifier_plugins.length} 个已启用）</h2>
                <div className="space-y-3 text-xs">
                  {runtimeSettings.verifier_plugins.map((p) => (
                    <div key={p.plugin_id} className="flex items-center justify-between border-b pb-2.5 last:border-none">
                      <div>
                        <div className="font-bold">{p.name}</div>
                        <div className="font-mono text-[11px] text-slate-400">{p.plugin_id}</div>
                      </div>
                      <span className="rounded-full bg-green-100 px-2.5 py-0.5 font-semibold text-green-700">已启用</span>
                    </div>
                  ))}
                </div>
              </div>

              <div className="rounded-xl border border-slate-200 bg-white p-5">
                <h2 className="mb-3 text-sm font-bold">飞桨 PaddleOCR-VL 官方接口与合规门禁</h2>
                {currentUser.role !== 'admin' && (
                  <div className="mb-3 rounded-lg border border-amber-200 bg-amber-50 px-3 py-2 text-xs text-amber-800">
                    当前为普通教师只读视图：仅系统管理员可修改全局飞桨产线与大模型引擎配置。
                  </div>
                )}
                <div className="space-y-3 text-xs">
                  <div>
                    <label className="mb-1 block font-semibold text-slate-600">
                      PaddleOCR-VL 服务地址（自建 /layout-parsing 或百度 AI Studio 托管 URL）
                    </label>
                    <input
                      value={runtimeSettings.paddleocr_vl_base_url}
                      onChange={(e) =>
                        setRuntimeSettings({ ...runtimeSettings, paddleocr_vl_base_url: e.target.value })
                      }
                      className="w-full rounded-lg border border-slate-300 px-3 py-1.5 font-mono"
                    />
                  </div>
                  <div>
                    <label className="mb-1 block font-semibold text-slate-600">
                      AI Studio Token（自建本地服务可留空，发送时自动采用 Authorization: token 格式）
                    </label>
                    <input
                      type="password"
                      value={newOcrToken}
                      placeholder={
                        runtimeSettings.paddleocr_vl_token
                          ? `已配置（${runtimeSettings.paddleocr_vl_token}），留空则保持不变`
                          : '请输入 AI Studio Token（自建本地服务可留空）'
                      }
                      onChange={(e) => setNewOcrToken(e.target.value)}
                      className="w-full rounded-lg border border-slate-300 px-3 py-1.5 font-mono"
                    />
                  </div>
                  <label className="flex items-center gap-2 font-semibold">
                    <input
                      type="checkbox"
                      checked={runtimeSettings.paddleocr_vl_mock_mode}
                      onChange={(e) =>
                        setRuntimeSettings({ ...runtimeSettings, paddleocr_vl_mock_mode: e.target.checked })
                      }
                    />
                    启用离线仿真 Mock 模式（无 GPU 调试时勾选，接入真实飞桨服务时取消勾选）
                  </label>
                  <div className="flex items-center justify-between rounded-lg border border-green-200 bg-green-50 p-3">
                    <div>
                      <div className="font-bold text-green-900">100% 强制人工复核门禁（不可关闭）</div>
                      <div className="text-[11px] text-green-700">任何 L1/L2/L3 题目均须教师终审确认后方可签发成绩</div>
                    </div>
                    <span className="rounded-full bg-green-600 px-2.5 py-0.5 font-bold text-white">系统锁定</span>
                  </div>
                  <div className="flex gap-2 pt-1">
                    <button
                      disabled={currentUser.role !== 'admin' || busy}
                      onClick={async () => {
                        try {
                          const saved = await saveSettings({ ...runtimeSettings, paddleocr_vl_token: newOcrToken });
                          setRuntimeSettings(saved);
                          setNewOcrToken('');
                          setStatusMsg('已保存飞桨 PaddleOCR-VL 与模型配置。');
                        } catch (err) {
                          setStatusMsg(`保存配置失败：${(err as Error).message}`);
                        }
                      }}
                      className="rounded-lg bg-blue-600 px-4 py-1.5 font-semibold text-white disabled:cursor-not-allowed disabled:opacity-40"
                    >
                      保存配置
                    </button>
                    <button
                      disabled={currentUser.role !== 'admin' || busy}
                      onClick={async () => {
                        try {
                          const probe = await testOcrConnection();
                          setStatusMsg(`连通性探测：${probe.detail}（${probe.endpoint}）`);
                        } catch (err) {
                          setStatusMsg(`连通性探测失败：${(err as Error).message}`);
                        }
                      }}
                      className="rounded-lg border border-slate-300 px-4 py-1.5 font-semibold text-slate-700 disabled:cursor-not-allowed disabled:opacity-40"
                    >
                      测试飞桨连通性
                    </button>
                  </div>
                </div>
              </div>
            </div>
          )}
        </main>
      </div>
    </div>
  );
}
