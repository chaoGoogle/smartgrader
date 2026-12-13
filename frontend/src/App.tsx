import React, { Suspense, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Alert } from 'antd';
import type {
  AnalyticsResponse,
  AssignmentDetail,
  AssignmentSummary,
  ConnectionProbe,
  GradeProgress,
  L3CheckItem,
  ProbeOverridePayload,
  QuestionItem,
  QuestionPayload,
  RosterEntry,
  RubricAnalyzePayload,
  RubricAnalyzeResult,
  RuntimeSettings,
  SubmissionDetail,
  TeacherProfile,
  UploadProgressState,
} from './api/client';
import {
  confirmSubmission,
  createAssignment,
  createQuestion,
  createSubmission,
  deleteAssignment,
  deleteQuestion,
  deleteSubmission,
  fetchAnalytics,
  fetchAiStatus,
  fetchAssignmentDetail,
  fetchAssignments,
  fetchCurrentUser,
  fetchGradeProgress,
  fetchReviewQueue,
  analyzeRubric,
  importRoster,
  regradeGrade,
  regradeAllAssignment,
  regradeSubmission,
  fetchSettings,
  guestTeacher,
  saveSettings,
  setUnauthorizedHandler,
  testLlmConnection,
  testOcrConnection,
  triggerGrading,
  updateAssignment,
  updateQuestion,
  uploadHomeworkImage,
} from './api/client';
import { Header } from './components/Header';
import { LogDrawer } from './components/LogDrawer';
import { Sidebar } from './components/Sidebar';
import { StartupIntroOverlay } from './components/StartupIntroOverlay';
import { ToastViewport, useToasts } from './components/Toast';
import { GlassButton } from './components/liquid-glass';
import { clearPrefetchCache, usePrefetchNext } from './hooks/usePrefetchNext';
import { OverviewPage } from './pages/OverviewPage';
import type { PageId, ReviewMode, UploadLogItem } from './types';
import { slimImageBeforeUpload } from './utils/imageSlimmer';
import type { SlimmedImageResult } from './utils/imageSlimmer';
import { COMPS_EXAMPLE_QUESTIONS } from './utils/compsExample';
import { isStartupAnimationEnabled, setStartupAnimationEnabled } from './utils/startupAnimation';

// 子页面按需加载：首屏只打包 OverviewPage，其余页面切到时才下载对应 chunk。
const AnalyticsPage = React.lazy(() =>
  import('./pages/AnalyticsPage').then((m) => ({ default: m.AnalyticsPage })),
);
const ReviewPage = React.lazy(() =>
  import('./pages/ReviewPage').then((m) => ({ default: m.ReviewPage })),
);
const RubricPage = React.lazy(() =>
  import('./pages/RubricPage').then((m) => ({ default: m.RubricPage })),
);
const SettingsPage = React.lazy(() =>
  import('./pages/SettingsPage').then((m) => ({ default: m.SettingsPage })),
);
const UploadPage = React.lazy(() =>
  import('./pages/UploadPage').then((m) => ({ default: m.UploadPage })),
);

let uploadLogSeq = 0;

export default function App(): React.ReactElement {
  const [authChecked, setAuthChecked] = useState(false);
  const [currentUser, setCurrentUser] = useState<TeacherProfile | null>(null);
  const [page, setPage] = useState<PageId>('overview');
  const [sidebarCollapsed, setSidebarCollapsed] = useState(false);

  const [assignments, setAssignments] = useState<AssignmentSummary[]>([]);
  const [activeId, setActiveId] = useState<number | null>(null);
  const [detail, setDetail] = useState<AssignmentDetail | null>(null);
  const [reviewQueue, setReviewQueue] = useState<SubmissionDetail[]>([]);
  const [reviewIdx, setReviewIdx] = useState(0);
  const [reviewMode, setReviewMode] = useState<ReviewMode>('paper');

  const [scoreEdits, setScoreEdits] = useState<Record<number, number>>({});
  const [scoreDrafts, setScoreDrafts] = useState<Record<number, string>>({});
  const [checklistEdits, setChecklistEdits] = useState<Record<number, L3CheckItem[]>>({});
  const [teacherComment, setTeacherComment] = useState('');

  const [selectedQuestionIdx, setSelectedQuestionIdx] = useState(0);
  const [analytics, setAnalytics] = useState<AnalyticsResponse | null>(null);
  const [runtimeSettings, setRuntimeSettings] = useState<RuntimeSettings | null>(null);
  const runtimeSettingsRef = useRef<RuntimeSettings | null>(null);
  runtimeSettingsRef.current = runtimeSettings;
  const savedSettingsRef = useRef<RuntimeSettings | null>(null);
  const aiProbeSeqRef = useRef(0);
  const [logDrawerOpen, setLogDrawerOpen] = useState(false);
  const [uploadLogs, setUploadLogs] = useState<UploadLogItem[]>([]);
  // 上传进度：currentFile/total 为 1-based 整数文件序号，percent 为整体百分比
  const [uploadProgress, setUploadProgress] = useState<UploadProgressState | null>(null);
  // 批量初评进度（后端 /grade-progress 轮询）
  const [gradingProgress, setGradingProgress] = useState<GradeProgress | null>(null);
  const [busy, setBusy] = useState(false);
  // 浪漫启动主题动画开关（持久化在 localStorage，可在设置页随时开关与预览）
  const [startupAnimEnabled, setStartupAnimEnabledState] = useState<boolean>(() =>
    isStartupAnimationEnabled(),
  );
  const [startupIntroOpen, setStartupIntroOpen] = useState<boolean>(() =>
    isStartupAnimationEnabled(),
  );
  const handleToggleStartupAnim = useCallback((enabled: boolean) => {
    setStartupAnimEnabledState(enabled);
    setStartupAnimationEnabled(enabled);
  }, []);
  // 启动及配置变更时自动检测 AI 服务连通性；连通失败时禁用所有 AI 操作，防止误触失败
  const [aiStatus, setAiStatus] = useState<{
    checked: boolean;
    checking: boolean;
    ok: boolean;
    detail: string;
    endpoint: string;
  }>({
    checked: false,
    checking: true,
    ok: false,
    detail: '',
    endpoint: '',
  });
  const { toasts, notify, dismiss } = useToasts();

  const aiAvailable = aiStatus.checked && aiStatus.ok;
  const aiUnavailableReason = aiStatus.checking
    ? '正在检测 AI 服务连通性…'
    : `AI 服务未连通（${aiStatus.detail || '请先在引擎设置检查服务地址'}），已暂停 AI 操作`;

  const probeAiConnectivity = useCallback(async () => {
    const seq = ++aiProbeSeqRef.current;
    setAiStatus((prev) => ({ ...prev, checking: true }));
    try {
      const probe = await fetchAiStatus();
      if (seq !== aiProbeSeqRef.current || !mountedRef.current) return;
      setAiStatus({
        checked: true,
        checking: false,
        ok: Boolean(probe?.ok),
        detail: probe?.detail || (probe?.ok ? 'AI 服务已连通' : '无法连接到 AI 服务'),
        endpoint: probe?.endpoint || '',
      });
    } catch (err) {
      if (seq !== aiProbeSeqRef.current || !mountedRef.current) return;
      setAiStatus({
        checked: true,
        checking: false,
        ok: false,
        detail: err instanceof Error ? err.message : 'AI 连通性检测失败',
        endpoint: '',
      });
    }
  }, []);

  const activeIdRef = useRef<number | null>(activeId);
  activeIdRef.current = activeId;
  const refreshSeqRef = useRef(0);
  const inflightAbortRef = useRef<AbortController | null>(null);

  const refreshActiveAssignment = useCallback(async (aid: number): Promise<boolean> => {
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
      if (!mountedRef.current || seq !== refreshSeqRef.current || activeIdRef.current !== aid) {
        return false;
      }
      setDetail(d);
      setReviewQueue(q.items);
      setAnalytics(a);
      return true;
    } catch (err) {
      if ((err as Error).name === 'AbortError') return false;
      throw err;
    }
  }, []);

  const clearActiveWorkspace = useCallback(() => {
    activeIdRef.current = null;
    refreshSeqRef.current += 1;
    inflightAbortRef.current?.abort();
    inflightAbortRef.current = null;
    setActiveId(null);
    setDetail(null);
    setReviewQueue([]);
    setAnalytics(null);
    setReviewIdx(0);
    setSelectedQuestionIdx(0);
    setReviewMode('paper');
  }, []);

  const bootstrap = useCallback(
    async (preferredId?: number | null) => {
      let me = await fetchCurrentUser();
      if (!me) me = (await guestTeacher()).user;
      setCurrentUser(me);
      setAuthChecked(true);
      const [list, cfg] = await Promise.all([fetchAssignments(), fetchSettings()]);
      setAssignments(list);
      savedSettingsRef.current = cfg;
      setRuntimeSettings(cfg);
      // 启动程序时自动检测 AI 服务连通性（非阻塞，失败时锁定 AI 操作并提示）
      void probeAiConnectivity();
      if (list.length > 0) {
        const targetId =
          preferredId && list.some((a) => a.id === preferredId) ? preferredId : list[0].id;
        activeIdRef.current = targetId;
        setActiveId(targetId);
        await refreshActiveAssignment(targetId);
      } else {
        activeIdRef.current = null;
        clearActiveWorkspace();
      }
    },
    [clearActiveWorkspace, probeAiConnectivity, refreshActiveAssignment],
  );

  const reauthPromiseRef = useRef<Promise<void> | null>(null);
  const lastSyncedSubIdRef = useRef<number | null>(null);
  const mountedRef = useRef(true);
  const gradeClearTimerRef = useRef<number | null>(null);
  const uploadClearTimerRef = useRef<number | null>(null);
  const [bootstrapError, setBootstrapError] = useState<string | null>(null);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      inflightAbortRef.current?.abort();
      if (gradeClearTimerRef.current !== null) window.clearTimeout(gradeClearTimerRef.current);
      if (uploadClearTimerRef.current !== null) window.clearTimeout(uploadClearTimerRef.current);
    };
  }, []);

  useEffect(() => {
    setUnauthorizedHandler(() => {
      // Single-flight 锁：页面并行请求同时返回 401 时只触发一次 guestTeacher + bootstrap，避免重登风暴
      if (reauthPromiseRef.current) return;
      clearPrefetchCache();
      reauthPromiseRef.current = guestTeacher()
        .then((res) => {
          if (!mountedRef.current) return;
          setCurrentUser(res.user);
          return bootstrap(activeIdRef.current);
        })
        .catch((err) => {
          if (mountedRef.current) {
            notify((err as Error)?.message || '会话恢复失败', 'error');
          }
        })
        .finally(() => {
          reauthPromiseRef.current = null;
        });
    });
    return () => setUnauthorizedHandler(null);
  }, [bootstrap]);

  const runInitialBootstrap = useCallback(() => {
    setBootstrapError(null);
    bootstrap().catch((err) => {
      setAuthChecked(true);
      const msg = (err as Error)?.message || '请确认后端服务已启动';
      setBootstrapError(msg);
      notify(`初始化失败：${msg}`, 'error');
    });
  }, [bootstrap]);

  useEffect(() => {
    runInitialBootstrap();
  }, [runInitialBootstrap]);

  const currentSub = reviewQueue[reviewIdx] ?? reviewQueue[0] ?? null;

  useEffect(() => {
    if (!currentSub) {
      lastSyncedSubIdRef.current = null;
      return;
    }
    const isSameSub = lastSyncedSubIdRef.current === currentSub.id;
    lastSyncedSubIdRef.current = currentSub.id;
    if (!isSameSub) {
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
    } else {
      // 同一份答卷刷新（如单题改判）时，仅补充新增题目字段，保留教师尚未提交的改分与勾选
      setScoreEdits((prev) => {
        const next = { ...prev };
        for (const g of currentSub.question_grades) {
          if (!(g.question_id in next)) next[g.question_id] = g.final_score;
        }
        return next;
      });
      setScoreDrafts((prev) => {
        const next = { ...prev };
        for (const g of currentSub.question_grades) {
          if (!(g.question_id in next)) next[g.question_id] = String(g.final_score);
        }
        return next;
      });
      setChecklistEdits((prev) => {
        const next = { ...prev };
        for (const g of currentSub.question_grades) {
          if (g.checklist_state_json?.length && !(g.question_id in next)) {
            next[g.question_id] = g.checklist_state_json;
          }
        }
        return next;
      });
    }
  }, [currentSub]);

  const previewUrls = useMemo(
    () => reviewQueue.map((s) => s.pages[0]?.preview_url),
    [reviewQueue],
  );
  const currentSubExtraPageUrls = useMemo(
    () => (currentSub?.pages ? currentSub.pages.slice(1).map((p) => p.preview_url) : []),
    [currentSub],
  );
  usePrefetchNext(previewUrls, reviewIdx, 2, currentSubExtraPageUrls);

  const handleSelectAssignment = useCallback(
    async (aid: number): Promise<boolean> => {
      const prevId = activeIdRef.current;
      activeIdRef.current = aid;
      setActiveId(aid);
      setReviewIdx(0);
      setSelectedQuestionIdx(0);
      setReviewMode('paper');
      try {
        return await refreshActiveAssignment(aid);
      } catch (err) {
        if (activeIdRef.current === aid) {
          activeIdRef.current = prevId;
          setActiveId(prevId);
        }
        notify(`切换任务失败：${(err as Error)?.message || '请稍后重试'}`, 'error');
        return false;
      }
    },
    [refreshActiveAssignment],
  );

  const handleOpenAssignment = useCallback(
    async (aid: number, targetPage: PageId) => {
      const ok = await handleSelectAssignment(aid);
      if (ok && activeIdRef.current === aid) {
        setPage(targetPage);
      }
    },
    [handleSelectAssignment],
  );

  const handleCreateAssignment = async (payload: {
    title: string;
    course_name: string;
    total_score: number;
    roster?: RosterEntry[];
    roster_json?: RosterEntry[];
    with_examples?: boolean;
  }): Promise<boolean> => {
    setBusy(true);
    let createdId: number | null = null;
    try {
      const created = await createAssignment(payload);
      createdId = created.id;
      // 计组特殊优化：勾选时一键附带经典 4 题模板（CISC/RISC · Cache · 原码乘 · 图 3.13）
      if (payload.with_examples) {
        for (const q of COMPS_EXAMPLE_QUESTIONS) {
          await createQuestion(created.id, q);
        }
      }
      setAssignments(await fetchAssignments());
      activeIdRef.current = created.id;
      setActiveId(created.id);
      setReviewIdx(0);
      setSelectedQuestionIdx(0);
      await refreshActiveAssignment(created.id);
      notify('成功', 'success');
      setPage('rubric');
      return true;
    } catch (err) {
      if (createdId !== null) {
        // 作业已建但建题中途失败：刷新任务列表并选中已建作业，防止产生隐形孤儿任务
        try {
          setAssignments(await fetchAssignments());
          activeIdRef.current = createdId;
          setActiveId(createdId);
          await refreshActiveAssignment(createdId);
        } catch {
          // ignore secondary refresh error
        }
      }
      notify(`创建任务失败：${(err as Error)?.message || '请稍后重试'}`, 'error');
      return false;
    } finally {
      setBusy(false);
    }
  };

  const handleUpdateAssignment = async (
    assignmentId: number,
    payload: {
      title?: string;
      course_name?: string;
      total_score?: number;
      roster_json?: RosterEntry[];
    },
  ): Promise<boolean> => {
    setBusy(true);
    try {
      await updateAssignment(assignmentId, payload);
      setAssignments(await fetchAssignments());
      if (activeId === assignmentId) {
        await refreshActiveAssignment(assignmentId);
      }
      notify('成功', 'success');
      return true;
    } catch (err) {
      notify(`更新任务失败：${(err as Error)?.message || '请稍后重试'}`, 'error');
      return false;
    } finally {
      setBusy(false);
    }
  };

  const handleDeleteAssignment = async (assignmentId: number, title: string) => {
    if (busy) return;
    setBusy(true);
    try {
      await deleteAssignment(assignmentId);
      const list = await fetchAssignments();
      setAssignments(list);
      if (activeId === assignmentId) {
        if (list.length > 0) {
          setReviewIdx(0);
          setSelectedQuestionIdx(0);
          setReviewMode('paper');
          activeIdRef.current = list[0].id;
          setActiveId(list[0].id);
          await refreshActiveAssignment(list[0].id);
        } else {
          clearActiveWorkspace();
        }
      }
      notify('成功', 'success');
    } catch (err) {
      notify(`删除任务「${title}」失败：${(err as Error)?.message || '请稍后重试'}`, 'error');
    } finally {
      setBusy(false);
    }
  };

  const handleCreateQuestion = async (payload: QuestionPayload): Promise<boolean> => {
    if (!activeId) return false;
    const targetAid = activeId;
    setBusy(true);
    try {
      const created = await createQuestion(targetAid, payload);
      const d = await fetchAssignmentDetail(targetAid);
      await refreshActiveAssignment(targetAid);
      setAssignments(await fetchAssignments());
      const newIdx = d.questions.findIndex((q) => q.id === created.id);
      setSelectedQuestionIdx(newIdx >= 0 ? newIdx : Math.max(0, d.questions.length - 1));
      notify('成功', 'success');
      return true;
    } catch (err) {
      notify(`创建题目失败：${(err as Error)?.message || '请稍后重试'}`, 'error');
      return false;
    } finally {
      setBusy(false);
    }
  };

  const handleUpdateQuestion = async (questionId: number, payload: QuestionPayload): Promise<boolean> => {
    if (!activeId) return false;
    setBusy(true);
    try {
      await updateQuestion(questionId, payload);
      await refreshActiveAssignment(activeId);
      setAssignments(await fetchAssignments());
      notify('成功', 'success');
      return true;
    } catch (err) {
      notify(`保存题目失败：${(err as Error)?.message || '请稍后重试'}`, 'error');
      return false;
    } finally {
      setBusy(false);
    }
  };

  // 删除本题标准参考图（保留采分清单与其他配置，不覆盖未保存编辑）
  const handleClearReferenceImage = async (question: QuestionItem): Promise<boolean> => {
    if (!activeId) return false;
    setBusy(true);
    try {
      await updateQuestion(question.id, {
        order_index: question.order_index,
        question_no: question.question_no,
        title: question.title,
        capability_tier: question.capability_tier,
        max_score: question.max_score,
        reference_image_id: null,
        diagram_as_scoring_point: question.diagram_as_scoring_point,
        verifier_plugin: question.verifier_plugin,
        verifier_params_json: question.verifier_params_json,
        checklist_items_json: question.checklist_items_json,
        custom_prompt: question.custom_prompt,
        standard_answer: question.standard_answer,
      });
      await refreshActiveAssignment(activeId);
      notify('成功', 'success');
      return true;
    } catch (err) {
      notify(`失败：${(err as Error).message || '删除失败'}`, 'error');
      return false;
    } finally {
      setBusy(false);
    }
  };

  const handleDeleteQuestion = async (questionId: number) => {
    if (!activeId) return;
    setBusy(true);
    try {
      await deleteQuestion(questionId);
      await refreshActiveAssignment(activeId);
      setAssignments(await fetchAssignments());
      notify('成功', 'success');
    } catch (err) {
      notify(`删除题目失败：${(err as Error)?.message || '请稍后重试'}`, 'error');
    } finally {
      setBusy(false);
    }
  };

  const handleRegradeAll = async (): Promise<void> => {
    if (!activeId) return;
    if (!aiAvailable) {
      notify(aiUnavailableReason, 'error');
      return;
    }
    const targetAid = activeId;
    setBusy(true);
    try {
      let count = 0;
      const finalProgress = await runAsyncGradeJob(targetAid, async () => {
        const res = await regradeAllAssignment(targetAid, { include_confirmed: false, force_ocr: false });
        if (typeof res?.regraded_count === 'number') count = res.regraded_count;
        return Boolean(res?.accepted);
      }, (final) => {
        if (final && typeof final.succeeded === 'number') count = final.succeeded;
      });
      const seq = ++refreshSeqRef.current;
      const controller = new AbortController();
      inflightAbortRef.current?.abort();
      inflightAbortRef.current = controller;
      const [d, q, a, list] = await Promise.all([
        fetchAssignmentDetail(targetAid, controller.signal),
        fetchReviewQueue(targetAid, controller.signal),
        fetchAnalytics(targetAid, controller.signal),
        fetchAssignments(controller.signal),
      ]);
      if (mountedRef.current && seq === refreshSeqRef.current) {
        setAssignments(list);
        if (activeIdRef.current === targetAid) {
          lastSyncedSubIdRef.current = null;
          setDetail(d);
          setReviewQueue(q.items);
          setAnalytics(a);
        }
      }
      if ((finalProgress?.failed ?? 0) > 0) {
        const reason = finalProgress?.last_error ? `（${finalProgress.last_error}）` : '';
        notify(`AI 复测部分完成：成功 ${count} 份，失败 ${finalProgress?.failed} 份${reason}`, 'error');
      } else {
        notify(`AI 复测完成 ${count} 份（已终审成绩已自动保护）`, 'success');
      }
    } catch (err) {
      if ((err as Error)?.name === 'AbortError') return;
      notify((err as Error)?.message || 'AI 复测失败', 'error');
    } finally {
      setBusy(false);
    }
  };

  const handleRegradeGrade = async (subId: number, gradeId: number, pageIndex: number): Promise<boolean> => {
    if (!activeId) return false;
    if (!aiAvailable) {
      notify(aiUnavailableReason, 'error');
      return false;
    }
    const targetAid = activeId;
    setBusy(true);
    try {
      await regradeGrade(subId, gradeId, pageIndex);
      const seq = ++refreshSeqRef.current;
      const controller = new AbortController();
      inflightAbortRef.current?.abort();
      inflightAbortRef.current = controller;
      const [d, q, a, list] = await Promise.all([
        fetchAssignmentDetail(targetAid, controller.signal),
        fetchReviewQueue(targetAid, controller.signal),
        fetchAnalytics(targetAid, controller.signal),
        fetchAssignments(controller.signal),
      ]);
      if (mountedRef.current && seq === refreshSeqRef.current) {
        setAssignments(list);
        if (activeIdRef.current === targetAid) {
          setDetail(d);
          setReviewQueue(q.items);
          setAnalytics(a);
          // 定向同步被改判单题的分数、草稿与清单，同时保留同份答卷其他题未保存的手工编辑
        const updatedSub = q.items.find((item) => item.id === subId);
        const updatedGrade = updatedSub?.question_grades.find((g) => g.id === gradeId);
        if (updatedGrade && lastSyncedSubIdRef.current === subId) {
          setScoreEdits((prev) => ({ ...prev, [updatedGrade.question_id]: updatedGrade.final_score }));
          setScoreDrafts((prev) => ({ ...prev, [updatedGrade.question_id]: String(updatedGrade.final_score) }));
          if (updatedGrade.checklist_state_json?.length) {
            setChecklistEdits((prev) => ({
              ...prev,
              [updatedGrade.question_id]: updatedGrade.checklist_state_json,
            }));
          }
        }
        }
      }
      notify('成功', 'success');
      return true;
    } catch (err) {
      if ((err as Error)?.name === 'AbortError') return false;
      notify(`失败：${(err as Error).message || '重判失败'}`, 'error');
      return false;
    } finally {
      setBusy(false);
    }
  };

  // 一键 AI 复测（单份）：按最新题目要求重判当前学生的全部题目（OCR 失败的答卷自动强制重跑 OCR）
  const handleRegradeCurrent = async (): Promise<void> => {
    if (!activeId || !currentSub) return;
    if (!aiAvailable) {
      notify(aiUnavailableReason, 'error');
      return;
    }
    const targetAid = activeId;
    setBusy(true);
    try {
      await regradeSubmission(currentSub.id, {
        force_ocr: currentSub.review_status === 'ocr_failed',
      });
      const seq = ++refreshSeqRef.current;
      const controller = new AbortController();
      inflightAbortRef.current?.abort();
      inflightAbortRef.current = controller;
      const [d, q, a, list] = await Promise.all([
        fetchAssignmentDetail(targetAid, controller.signal),
        fetchReviewQueue(targetAid, controller.signal),
        fetchAnalytics(targetAid, controller.signal),
        fetchAssignments(controller.signal),
      ]);
      if (mountedRef.current && seq === refreshSeqRef.current) {
        setAssignments(list);
        if (activeIdRef.current === targetAid) {
          lastSyncedSubIdRef.current = null;
          setDetail(d);
          setReviewQueue(q.items);
          setAnalytics(a);
        }
      }
      notify('本份 AI 复测完成', 'success');
    } catch (err) {
      if ((err as Error)?.name === 'AbortError') return;
      notify(`失败：${(err as Error).message || '复测失败'}`, 'error');
    } finally {
      setBusy(false);
    }
  };

  // 一键 AI 分析采分点：题目/标准答案/（可选）参考图 → 清单草案，
  // 回填题目与标准页清单编辑器（不落库，随「保存修改」生效）。
  const handleAnalyzeRubric = async (
    payload: RubricAnalyzePayload,
  ): Promise<RubricAnalyzeResult | null> => {
    if (!aiAvailable) {
      notify(aiUnavailableReason, 'error');
      return null;
    }
    try {
      const res = await analyzeRubric(payload);
      if (res.degraded) {
        notify(`AI 采分点分析已降级（${res.checklist_items.length} 项），请人工核对`, 'info');
      } else {
        notify(`采分点分析完成（${res.checklist_items.length} 项）`, 'success');
      }
      return res;
    } catch (err) {
      notify(`采分点分析失败：${(err as Error)?.message || '请稍后重试'}`, 'error');
      return null;
    }
  };

  // 上传标准参考图（走 /api/images/upload + XHR 进度，绝不触发 OCR 或修改采分清单）
  const handleUploadReferenceImage = async (
    file: File,
    onProgress: (percent: number) => void,
    persistQuestion?: QuestionItem | null,
  ): Promise<{ asset_id: number; preview_url: string } | null> => {
    setBusy(true);
    try {
      let uploadFile = file;
      if (runtimeSettings?.image_lossless_slim_enabled !== false) {
        try {
          const slim = await slimImageBeforeUpload(file, 2560);
          uploadFile = slim.file;
        } catch {
          uploadFile = file;
        }
      }
      const uploaded = await uploadHomeworkImage(uploadFile, onProgress);
      if (persistQuestion && activeId) {
        await updateQuestion(persistQuestion.id, {
          order_index: persistQuestion.order_index,
          question_no: persistQuestion.question_no,
          title: persistQuestion.title,
          capability_tier: persistQuestion.capability_tier,
          max_score: persistQuestion.max_score,
          reference_image_id: uploaded.asset_id,
          diagram_as_scoring_point: persistQuestion.diagram_as_scoring_point,
          verifier_plugin: persistQuestion.verifier_plugin,
          verifier_params_json: persistQuestion.verifier_params_json,
          checklist_items_json: persistQuestion.checklist_items_json,
          custom_prompt: persistQuestion.custom_prompt,
          standard_answer: persistQuestion.standard_answer,
        });
        await refreshActiveAssignment(activeId);
      }
      notify('成功', 'success');
      return { asset_id: uploaded.asset_id, preview_url: uploaded.preview_url };
    } catch (err) {
      notify(`失败：${(err as Error).message || '上传失败'}`, 'error');
      return null;
    } finally {
      setBusy(false);
    }
  };

  // 批量初评：串行链式轮询防重叠 + 卸载/新任务自动清理进度定时器
  const runAsyncGradeJob = useCallback(
    async (
      aid: number,
      trigger: () => Promise<boolean>,
      onFinish?: (final: GradeProgress | null) => void,
    ) => {
      if (gradeClearTimerRef.current !== null) {
        window.clearTimeout(gradeClearTimerRef.current);
        gradeClearTimerRef.current = null;
      }
      setGradingProgress({
        assignment_id: aid,
        running: true,
        total: 0,
        processed: 0,
        failed: 0,
        current_student: '',
        current_question: '',
      });
      let finalProgress: GradeProgress | null = null;
      let stopped = false;
      let pollTimer: number | null = null;
      const schedulePoll = () => {
        if (stopped || !mountedRef.current) return;
        pollTimer = window.setTimeout(() => {
          void fetchGradeProgress(aid)
            .then((p) => {
              if (!stopped && mountedRef.current) {
                finalProgress = p;
                setGradingProgress(p);
              }
            })
            .catch(() => undefined)
            .finally(() => {
              if (!stopped && mountedRef.current) schedulePoll();
            });
        }, 600);
      };
      schedulePoll();
      try {
        const isAsync = await trigger();
        if (isAsync) {
          stopped = true;
          if (pollTimer !== null) window.clearTimeout(pollTimer);
          // 轮询直到后台批量批改/复测任务完成（running === false），连续失败 15 次熔断防死循环
          let consecutiveFailures = 0;
          const MAX_POLL_FAILURES = 15;
          while (mountedRef.current) {
            await new Promise((r) => window.setTimeout(r, 400));
            if (!mountedRef.current) break;
            const p = await fetchGradeProgress(aid).catch(() => null);
            if (p) {
              consecutiveFailures = 0;
              finalProgress = p;
              setGradingProgress(p);
              if (!p.running) break;
            } else {
              consecutiveFailures += 1;
              if (consecutiveFailures >= MAX_POLL_FAILURES) {
                throw new Error('批改进度查询连续失败，请检查后端服务状态后刷新页面');
              }
            }
          }
          if (finalProgress?.last_error && (finalProgress.succeeded ?? 0) === 0) {
            throw new Error(finalProgress.last_error);
          }
        }
      } finally {
        stopped = true;
        if (pollTimer !== null) window.clearTimeout(pollTimer);
        if (mountedRef.current) {
          const latest = await fetchGradeProgress(aid).catch(() => finalProgress);
          if (latest && mountedRef.current) {
            finalProgress = latest;
            setGradingProgress(latest);
          }
          onFinish?.(finalProgress);
          gradeClearTimerRef.current = window.setTimeout(() => {
            gradeClearTimerRef.current = null;
            if (mountedRef.current) setGradingProgress(null);
          }, 1200);
        }
      }
      return finalProgress;
    },
    [],
  );

  const runGradingWithProgress = useCallback(
    async (aid: number): Promise<GradeProgress | null> =>
      runAsyncGradeJob(aid, async () => {
        const res = await triggerGrading(aid);
        return Boolean(res?.accepted);
      }),
    [runAsyncGradeJob],
  );

  // 单张瘦身上传（单学生 / 批量上传共用）：按全局整数序号推进度并产出瘦身日志条目。
  const uploadFilesWithProgress = async (
    files: File[],
    startOffset: number,
    totalCount: number,
    newLogs: UploadLogItem[],
  ): Promise<number[]> => {
    const assetIds: number[] = [];
    for (const [i, f] of files.entries()) {
      const currentFile = startOffset + i + 1;
      setUploadProgress({
        currentFile,
        total: totalCount,
        percent: Math.round(((startOffset + i) / totalCount) * 100),
      });
      const slimEnabled = runtimeSettings?.image_lossless_slim_enabled !== false;
      let fileToUpload = f;
      let origSize = f.size;
      let slimSize = f.size;
      let mimeInfo = f.type || 'image';
      let savedPct = '0.0%';
      if (slimEnabled) {
        const slim: SlimmedImageResult = await slimImageBeforeUpload(f, 2560);
        fileToUpload = slim.file;
        origSize = slim.originalSize;
        slimSize = slim.slimmedSize;
        mimeInfo = slim.mimeType;
        savedPct = slim.savedPercent;
      }
      const uploaded = await uploadHomeworkImage(fileToUpload, (p) => {
        const clampedP = Math.min(100, Math.max(0, p));
        setUploadProgress({
          currentFile,
          total: totalCount,
          percent: Math.min(
            100,
            Math.round(((startOffset + i + clampedP / 100) / totalCount) * 100),
          ),
        });
      });
      assetIds.push(uploaded.asset_id);
      const origMb = (origSize / 1024 / 1024).toFixed(2);
      const slimKb = (slimSize / 1024).toFixed(0);
      newLogs.push({
        id: ++uploadLogSeq,
        name: f.name,
        info: `${origMb}MB → ${slimKb}KB (${mimeInfo}, 节省 ${savedPct})${uploaded.deduplicated ? ' · 已去重复用' : ''}`,
      });
    }
    return assetIds;
  };

  const handleUploadHomework = async (
    studentNo: string,
    studentName: string,
    files: File[],
    autoGrade: boolean,
    mode: 'replace' | 'append' = 'replace',
  ): Promise<boolean> => {
    if (files.length === 0 || !activeId) return false;
    if (uploadClearTimerRef.current !== null) {
      window.clearTimeout(uploadClearTimerRef.current);
      uploadClearTimerRef.current = null;
    }
    setBusy(true);
    setUploadProgress({ currentFile: 1, total: files.length, percent: 0 });
    try {
      const newLogs: UploadLogItem[] = [];
      const assetIds = await uploadFilesWithProgress(files, 0, files.length, newLogs);
      setUploadProgress({ currentFile: files.length, total: files.length, percent: 100 });
      await createSubmission(activeId, studentNo, studentName, assetIds, mode);
      setUploadLogs((prev) => [...newLogs, ...prev]);
      lastSyncedSubIdRef.current = null;
      await refreshActiveAssignment(activeId);
      setAssignments(await fetchAssignments());
      if (autoGrade) {
        try {
          await runGradingWithProgress(activeId);
          lastSyncedSubIdRef.current = null;
          await refreshActiveAssignment(activeId);
          setAssignments(await fetchAssignments());
        } catch (gradeErr) {
          lastSyncedSubIdRef.current = null;
          try {
            await refreshActiveAssignment(activeId);
            setAssignments(await fetchAssignments());
          } catch {
            // 忽略刷新异常，保留上传成功状态
          }
          notify(
            `答卷已保存，但自动初评失败：${(gradeErr as Error)?.message || '未知错误'}`,
            'error',
          );
          return true;
        }
      }
      notify(mode === 'append' ? '已追加页并保存' : '上传成功', 'success');
      return true;
    } catch (err) {
      notify((err as Error)?.message || '上传失败', 'error');
      return false;
    } finally {
      setBusy(false);
      uploadClearTimerRef.current = window.setTimeout(() => {
        uploadClearTimerRef.current = null;
        if (mountedRef.current) setUploadProgress(null);
      }, 800);
    }
  };

  // 批量上传：逐份容错提交，部分失败时仍刷新已入库记录并返回失败学号列表供队列保留。
  const handleBatchUploadHomework = async (
    groups: Array<{ student_no: string; student_name: string; files: File[]; mode?: 'replace' | 'append' }>,
    autoGrade: boolean,
  ): Promise<{ ok: boolean; failedStudentNos: string[] }> => {
    if (groups.length === 0 || !activeId) return { ok: false, failedStudentNos: [] };
    if (uploadClearTimerRef.current !== null) {
      window.clearTimeout(uploadClearTimerRef.current);
      uploadClearTimerRef.current = null;
    }
    const totalCount = groups.reduce((acc, g) => acc + g.files.length, 0);
    setBusy(true);
    setUploadProgress({ currentFile: 1, total: totalCount, percent: 0 });
    const newLogs: UploadLogItem[] = [];
    const failedStudentNos: string[] = [];
    let succeededCount = 0;
    let firstErrMsg = '';
    try {
      let done = 0;
      for (const g of groups) {
        try {
          const assetIds = await uploadFilesWithProgress(g.files, done, totalCount, newLogs);
          await createSubmission(activeId, g.student_no, g.student_name, assetIds, g.mode ?? 'replace');
          succeededCount++;
        } catch (err) {
          failedStudentNos.push(g.student_no);
          if (!firstErrMsg) firstErrMsg = (err as Error)?.message || '上传失败';
        } finally {
          done += g.files.length;
        }
      }
      setUploadProgress({ currentFile: totalCount, total: totalCount, percent: 100 });
      if (newLogs.length > 0) {
        setUploadLogs((prev) => [...newLogs, ...prev]);
      }
      if (succeededCount > 0) {
        lastSyncedSubIdRef.current = null;
        await refreshActiveAssignment(activeId);
        setAssignments(await fetchAssignments());
        if (autoGrade) {
          try {
            await runGradingWithProgress(activeId);
            lastSyncedSubIdRef.current = null;
            await refreshActiveAssignment(activeId);
            setAssignments(await fetchAssignments());
          } catch (gradeErr) {
            notify(
              `答卷已上传，但自动初评失败：${(gradeErr as Error)?.message || '请稍后手动触发一键判分'}`,
              'error',
            );
          }
        }
      }
      if (failedStudentNos.length === 0) {
        notify(`批量上传完成（${succeededCount} 名学生）`, 'success');
        return { ok: true, failedStudentNos: [] };
      }
      notify(
        `已成功上传 ${succeededCount} 份，${failedStudentNos.length} 份失败（${firstErrMsg}），失败项已保留在队列中`,
        'error',
      );
      return { ok: false, failedStudentNos };
    } catch (err) {
      if (succeededCount > 0) {
        await refreshActiveAssignment(activeId).catch(() => undefined);
        await fetchAssignments().then(setAssignments).catch(() => undefined);
      }
      notify((err as Error)?.message || '批量上传失败', 'error');
      return { ok: false, failedStudentNos };
    } finally {
      setBusy(false);
      if (uploadClearTimerRef.current !== null) {
        window.clearTimeout(uploadClearTimerRef.current);
      }
      uploadClearTimerRef.current = window.setTimeout(() => {
        uploadClearTimerRef.current = null;
        if (mountedRef.current) setUploadProgress(null);
      }, 800);
    }
  };

  // 收图页保存学生名单：导入 / 更新本任务的班级名单（支持年级与同年级多班级分类）。
  const handleSaveRoster = async (roster: RosterEntry[]): Promise<boolean> => {
    if (!activeId || !detail) return false;
    return handleUpdateAssignment(activeId, {
      title: detail.title,
      course_name: detail.course_name,
      total_score: detail.total_score,
      roster_json: roster,
    });
  };

  // Excel / CSV 名单解析：返回去重草案（含年级/班级），由收图页名单弹窗回填合并、教师确认保存。
  const handleImportRosterFile = async (file: File): Promise<RosterEntry[]> => {
    if (!activeId) return [];
    const res = await importRoster(activeId, file);
    notify(`解析到 ${res.count} 名学生`, 'success');
    return res.roster_json;
  };

  const handleTriggerGrading = async () => {
    if (!activeId) return;
    if (!aiAvailable) {
      notify(aiUnavailableReason, 'error');
      return;
    }
    setBusy(true);
    try {
      const finalProgress = await runGradingWithProgress(activeId);
      lastSyncedSubIdRef.current = null;
      await refreshActiveAssignment(activeId);
      setAssignments(await fetchAssignments());
      if ((finalProgress?.failed ?? 0) > 0) {
        const reason = finalProgress?.last_error ? `（${finalProgress.last_error}）` : '';
        notify(`批量初评部分完成：成功 ${finalProgress?.succeeded ?? 0} 份，失败 ${finalProgress?.failed} 份${reason}`, 'error');
      } else {
        notify('成功', 'success');
      }
    } catch (err) {
      notify(`批量初评失败：${(err as Error)?.message || '请稍后重试'}`, 'error');
    } finally {
      setBusy(false);
    }
  };

  const handleDeleteSubmission = async (submissionId: number) => {
    if (!activeId) return;
    setBusy(true);
    try {
      await deleteSubmission(submissionId);
      await refreshActiveAssignment(activeId);
      setAssignments(await fetchAssignments());
      setReviewIdx(0);
      notify('成功', 'success');
    } catch (err) {
      notify(`删除答卷失败：${(err as Error)?.message || '请稍后重试'}`, 'error');
    } finally {
      setBusy(false);
    }
  };

  const handleScoreDraftChange = (questionId: number, maxScore: number, draft: string) => {
    setScoreDrafts((prev) => ({ ...prev, [questionId]: draft }));
    const raw = Number(draft);
    const clamped =
      draft !== '' && Number.isFinite(raw) ? Math.min(maxScore, Math.max(0, raw)) : 0;
    setScoreEdits((prev) => ({ ...prev, [questionId]: clamped }));
  };

  const handleScoreDraftBlur = (questionId: number, fallbackScore: number) => {
    const normalized = scoreEdits[questionId] ?? fallbackScore;
    setScoreDrafts((prev) => ({ ...prev, [questionId]: String(normalized) }));
  };

  const toggleL3Check = (questionId: number, itemId: string, maxScore: number) => {
    const list = (checklistEdits[questionId] || []).map((item) =>
      item.id === itemId ? { ...item, checked: !item.checked } : item,
    );
    const rawSum = list.reduce((acc, it) => acc + (it.checked ? it.points : 0), 0);
    const sum = Math.min(maxScore, Number(rawSum.toFixed(1)));
    setChecklistEdits((prev) => ({ ...prev, [questionId]: list }));
    setScoreEdits((s) => ({ ...s, [questionId]: sum }));
    setScoreDrafts((s) => ({ ...s, [questionId]: String(sum) }));
  };

  const handleConfirmCurrent = useCallback(async () => {
    if (
      !currentSub ||
      !activeId ||
      currentSub.review_status === 'pending_ocr' ||
      currentSub.review_status === 'ocr_failed' ||
      currentSub.question_grades.length === 0
    ) {
      return;
    }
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
        setDetail(d);
        setReviewQueue(q.items);
        setAnalytics(a);
        setAssignments(list);
        const nextPendingIdx = q.items.findIndex(
          (item) => item.review_status !== 'teacher_confirmed',
        );
        setReviewIdx(nextPendingIdx >= 0 ? nextPendingIdx : 0);
      }
      notify('成功', 'success');
    } catch (err) {
      if ((err as Error).name === 'AbortError') return;
      notify(`终审确认失败：${(err as Error)?.message || '请稍后重试'}`, 'error');
    } finally {
      setBusy(false);
    }
  }, [activeId, checklistEdits, currentSub, scoreEdits, teacherComment]);

  const handleSaveSettings = async (newLlmKey: string, clearLlmKey = false): Promise<boolean> => {
    if (!runtimeSettings) return false;
    setBusy(true);
    try {
      const payload: Partial<RuntimeSettings> = {
        ocr_prompt: runtimeSettings.ocr_prompt,
        analyze_rubric_prompt: runtimeSettings.analyze_rubric_prompt ?? '',
        llm_api_base_url: runtimeSettings.llm_api_base_url,
        llm_model_name: runtimeSettings.llm_model_name,
        llm_timeout_seconds: runtimeSettings.llm_timeout_seconds ?? 120,
        llm_max_tokens: runtimeSettings.llm_max_tokens ?? 2048,
        image_lossless_slim_enabled: runtimeSettings.image_lossless_slim_enabled,
      };
      if (clearLlmKey) {
        payload.llm_api_key = '';
      } else if (newLlmKey.trim()) {
        payload.llm_api_key = newLlmKey.trim();
      }
      const saved = await saveSettings(payload);
      savedSettingsRef.current = saved;
      setRuntimeSettings(saved);
      notify('成功', 'success');
      void probeAiConnectivity();
      return true;
    } catch (err) {
      notify((err as Error)?.message || '保存配置失败', 'error');
      return false;
    } finally {
      setBusy(false);
    }
  };

  const isProbingSavedConfig = (override?: ProbeOverridePayload): boolean => {
    if (!override) return true;
    const saved = savedSettingsRef.current;
    if (!saved) return false;
    // 若携带未保存的新密钥或清空密钥标记，则属于草稿探测，不应覆盖全局已保存配置状态
    if (override.llm_api_key !== undefined) return false;
    return (
      (override.llm_api_base_url ?? '').trim() === (saved.llm_api_base_url ?? '').trim() &&
      (override.llm_model_name ?? '').trim() === (saved.llm_model_name ?? '').trim()
    );
  };

  // 连通性探测不动全局 busy，避免整页表单被禁用造成闪烁；按钮自身的加载态由 SettingsPage 维护。
  const handleTestOcr = async (override?: ProbeOverridePayload): Promise<ConnectionProbe | null> => {
    const probingSaved = isProbingSavedConfig(override);
    const seq = probingSaved ? ++aiProbeSeqRef.current : -1;
    try {
      const probe = await testOcrConnection(override);
      if (probingSaved && isProbingSavedConfig(override) && seq === aiProbeSeqRef.current && mountedRef.current) {
        setAiStatus({
          checked: true,
          checking: false,
          ok: Boolean(probe.ok),
          detail: probe.detail || '',
          endpoint: probe.endpoint || '',
        });
      }
      notify(probe.ok ? '成功' : probe.detail || '失败', probe.ok ? 'success' : 'error');
      return probe;
    } catch (err) {
      const detail = err instanceof Error ? err.message : '失败';
      const endpoint = override?.llm_api_base_url ?? savedSettingsRef.current?.llm_api_base_url ?? '';
      if (probingSaved && isProbingSavedConfig(override) && seq === aiProbeSeqRef.current && mountedRef.current) {
        setAiStatus({
          checked: true,
          checking: false,
          ok: false,
          detail,
          endpoint,
        });
      }
      notify(detail, 'error');
      return { ok: false, endpoint, detail };
    }
  };

  const handleTestLlm = async (override?: ProbeOverridePayload): Promise<ConnectionProbe | null> => {
    const probingSaved = isProbingSavedConfig(override);
    const seq = probingSaved ? ++aiProbeSeqRef.current : -1;
    try {
      const probe = await testLlmConnection(override);
      if (probingSaved && isProbingSavedConfig(override) && seq === aiProbeSeqRef.current && mountedRef.current) {
        setAiStatus({
          checked: true,
          checking: false,
          ok: Boolean(probe.ok),
          detail: probe.detail || '',
          endpoint: probe.endpoint || '',
        });
      }
      notify(probe.ok ? '成功' : probe.detail || '失败', probe.ok ? 'success' : 'error');
      return probe;
    } catch (err) {
      const detail = err instanceof Error ? err.message : '失败';
      const endpoint = override?.llm_api_base_url ?? savedSettingsRef.current?.llm_api_base_url ?? '';
      if (probingSaved && isProbingSavedConfig(override) && seq === aiProbeSeqRef.current && mountedRef.current) {
        setAiStatus({
          checked: true,
          checking: false,
          ok: false,
          detail,
          endpoint,
        });
      }
      notify(detail, 'error');
      return { ok: false, endpoint, detail };
    }
  };

  const handleToggleSidebar = useCallback(() => {
    setSidebarCollapsed((c) => !c);
  }, []);
  const handleGoReview = useCallback(() => {
    setPage('review');
  }, []);
  const handleOpenLogs = useCallback(() => {
    setLogDrawerOpen(true);
  }, []);
  const handleSelectAssignmentCb = useCallback(
    (id: number) => {
      void handleSelectAssignment(id);
    },
    [handleSelectAssignment],
  );

  if (!authChecked) {
    return (
      <div className="lg-ambient-stage grid min-h-screen place-items-center text-sm text-slate-600">
        正在校验教师登录状态…
      </div>
    );
  }

  if (!currentUser) {
    return (
      <div className="lg-ambient-stage grid min-h-screen place-items-center p-4 text-sm text-slate-600">
        {bootstrapError ? (
          <div className="max-w-md rounded-2xl border border-rose-200 bg-white/90 p-6 text-center shadow-sm">
            <div className="text-base font-semibold text-rose-700">无法连接到后端服务</div>
            <p className="mt-2 text-xs text-slate-600">{bootstrapError}</p>
            <div className="mt-4">
              <GlassButton
                material="tinted"
                size="md"
                className="bg-[#3291ff] text-white"
                onClick={runInitialBootstrap}
              >
                重试连接
              </GlassButton>
            </div>
          </div>
        ) : (
          '正在准备工作台…'
        )}
        <ToastViewport toasts={toasts} onDismiss={dismiss} />
      </div>
    );
  }

  const pendingCount = detail?.pending_review_count ?? 0;

  return (
    <div className="lg-ambient-stage flex min-h-screen text-slate-900">
      <Sidebar
        page={page}
        onNavigate={setPage}
        collapsed={sidebarCollapsed}
        onToggleCollapse={handleToggleSidebar}
        detail={detail}
        currentUser={currentUser}
      />

      <div className="flex min-w-0 flex-1 flex-col">
        <Header
          page={page}
          assignments={assignments}
          activeId={activeId}
          onSelectAssignment={handleSelectAssignmentCb}
          onGoReview={handleGoReview}
          onOpenLogs={handleOpenLogs}
          pendingCount={pendingCount}
          busy={busy}
        />

        <LogDrawer
          open={logDrawerOpen}
          onClose={() => setLogDrawerOpen(false)}
          isAdmin={currentUser.role === 'admin'}
        />

        <ToastViewport toasts={toasts} onDismiss={dismiss} />
        <StartupIntroOverlay open={startupIntroOpen} onFinish={() => setStartupIntroOpen(false)} />

        {aiStatus.checked && !aiStatus.ok && (
          <div data-testid="ai-connectivity-banner" className="px-6 pt-3">
            <Alert
              type="error"
              showIcon
              message="AI 服务连通性检测失败，已禁用 AI 初评、AI 复测与 AI 分析采分点操作"
              description={
                <span className="text-xs text-slate-700">
                  {aiStatus.detail || '无法连接到已配置的大模型/OCR 服务'}
                  {aiStatus.endpoint ? `（当前地址：${aiStatus.endpoint}）` : ''}
                  。上传答卷、人工复核与成绩导出等非 AI 功能仍可正常使用。
                </span>
              }
              action={
                <div className="flex items-center gap-2">
                  <GlassButton
                    size="sm"
                    disabled={aiStatus.checking}
                    onClick={() => void probeAiConnectivity()}
                  >
                    {aiStatus.checking ? '检测中…' : '重新检测'}
                  </GlassButton>
                  {page !== 'settings' && (
                    <GlassButton
                      size="sm"
                      material="tinted"
                      className="bg-[#3291ff] text-white"
                      onClick={() => setPage('settings')}
                    >
                      前往引擎设置
                    </GlassButton>
                  )}
                </div>
              }
            />
          </div>
        )}

        <main className={page === 'review' ? 'min-w-0 flex-1' : 'min-w-0 flex-1 px-6 py-5'}>
          <Suspense
            fallback={<div className="p-6 text-sm text-slate-600">正在加载页面…</div>}
          >
          {page === 'overview' && (
            <OverviewPage
              assignments={assignments}
              activeId={activeId}
              busy={busy}
              onCreateAssignment={handleCreateAssignment}
              onUpdateAssignment={handleUpdateAssignment}
              onDeleteAssignment={handleDeleteAssignment}
              onOpenAssignment={handleOpenAssignment}
            />
          )}

          {page === 'rubric' && (
            <RubricPage
              detail={detail}
              selectedQuestionIdx={selectedQuestionIdx}
              onSelectQuestionIdx={setSelectedQuestionIdx}
              busy={busy}
              aiAvailable={aiAvailable}
              aiUnavailableReason={aiUnavailableReason}
              onCreateQuestion={handleCreateQuestion}
              onUpdateQuestion={handleUpdateQuestion}
              onDeleteQuestion={handleDeleteQuestion}
              onUploadReferenceImage={handleUploadReferenceImage}
              onAnalyzeRubric={handleAnalyzeRubric}
              onClearReferenceImage={handleClearReferenceImage}
              imageLosslessSlimEnabled={runtimeSettings?.image_lossless_slim_enabled !== false}
              onGoOverview={() => setPage('overview')}
            />
          )}

          {page === 'upload' && (
            <UploadPage
              detail={detail}
              submissions={reviewQueue}
              uploadLogs={uploadLogs}
              uploadProgress={uploadProgress}
              gradingProgress={gradingProgress}
              busy={busy}
              aiAvailable={aiAvailable}
              aiUnavailableReason={aiUnavailableReason}
              onUploadHomework={handleUploadHomework}
              onBatchUploadHomework={handleBatchUploadHomework}
              onSaveRoster={handleSaveRoster}
              onImportRosterFile={handleImportRosterFile}
              onTriggerGrading={handleTriggerGrading}
              onDeleteSubmission={handleDeleteSubmission}
              onOpenReviewForStudent={(subId) => {
                const idx = reviewQueue.findIndex((s) => s.id === subId);
                setReviewIdx(idx >= 0 ? idx : 0);
                setPage('review');
              }}
              onGoOverview={() => setPage('overview')}
            />
          )}

          {page === 'review' && (
            <ReviewPage
              detail={detail}
              reviewQueue={reviewQueue}
              reviewIdx={reviewIdx}
              onSelectReviewIdx={setReviewIdx}
              reviewMode={reviewMode}
              onChangeReviewMode={setReviewMode}
              scoreEdits={scoreEdits}
              scoreDrafts={scoreDrafts}
              onScoreDraftChange={handleScoreDraftChange}
              onScoreDraftBlur={handleScoreDraftBlur}
              checklistEdits={checklistEdits}
              onToggleL3Check={toggleL3Check}
              teacherComment={teacherComment}
              onTeacherCommentChange={setTeacherComment}
              onConfirmCurrent={handleConfirmCurrent}
              onRegradeGrade={handleRegradeGrade}
              onRegradeAll={handleRegradeAll}
              onRegradeCurrent={handleRegradeCurrent}
              busy={busy}
              aiAvailable={aiAvailable}
              aiUnavailableReason={aiUnavailableReason}
              onGoOverview={() => setPage('overview')}
              onGoUpload={() => setPage('upload')}
            />
          )}

          {page === 'analytics' && (
            <AnalyticsPage
              detail={detail}
              analytics={analytics}
              onGoOverview={() => setPage('overview')}
              onGoReview={() => setPage('review')}
            />
          )}

          {page === 'settings' && (
            <SettingsPage
              runtimeSettings={runtimeSettings}
              currentUser={currentUser}
              busy={busy}
              onChangeSettings={setRuntimeSettings}
              onSaveSettings={handleSaveSettings}
              onTestOcr={handleTestOcr}
              onTestLlm={handleTestLlm}
              onOpenLogs={() => setLogDrawerOpen(true)}
              startupAnimEnabled={startupAnimEnabled}
              onToggleStartupAnim={handleToggleStartupAnim}
              onPreviewStartupAnim={() => setStartupIntroOpen(true)}
            />
          )}
          </Suspense>
        </main>
      </div>
    </div>
  );
}
