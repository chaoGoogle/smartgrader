import React, { Suspense, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type {
  AnalyticsResponse,
  AssignmentDetail,
  AssignmentSummary,
  GradeProgress,
  L3CheckItem,
  QuestionItem,
  QuestionPayload,
  RubricAnalyzePayload,
  RubricAnalyzeResult,
  RuntimeSettings,
  SubmissionDetail,
  TeacherProfile,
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
  reverseRubricImage,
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
import { Sidebar } from './components/Sidebar';
import { ToastViewport, useToasts } from './components/Toast';
import { clearPrefetchCache, usePrefetchNext } from './hooks/usePrefetchNext';
import { OverviewPage } from './pages/OverviewPage';
import type { PageId, ReviewMode, UploadLogItem } from './types';
import { slimImageBeforeUpload } from './utils/imageSlimmer';
import type { SlimmedImageResult } from './utils/imageSlimmer';
import { COMPS_EXAMPLE_QUESTIONS } from './utils/compsExample';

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
  const [uploadLogs, setUploadLogs] = useState<UploadLogItem[]>([]);
  // 上传进度：current/total 为第几份，percent 为整体百分比
  const [uploadProgress, setUploadProgress] = useState<{
    current: number;
    total: number;
    percent: number;
  } | null>(null);
  // 批量初评进度（后端 /grade-progress 轮询）
  const [gradingProgress, setGradingProgress] = useState<GradeProgress | null>(null);
  const [busy, setBusy] = useState(false);
  const { toasts, notify } = useToasts();

  const refreshSeqRef = useRef(0);
  const inflightAbortRef = useRef<AbortController | null>(null);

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
      if (seq !== refreshSeqRef.current) return;
      setDetail(d);
      setReviewQueue(q.items);
      setAnalytics(a);
    } catch (err) {
      if ((err as Error).name === 'AbortError') return;
      throw err;
    }
  }, []);

  const clearActiveWorkspace = useCallback(() => {
    setActiveId(null);
    setDetail(null);
    setReviewQueue([]);
    setAnalytics(null);
    setReviewIdx(0);
    setSelectedQuestionIdx(0);
  }, []);

  const bootstrap = useCallback(
    async (preferredId?: number | null) => {
      let me = await fetchCurrentUser();
      if (!me) me = (await guestTeacher()).user;
      setCurrentUser(me);
      setAuthChecked(true);
      const [list, cfg] = await Promise.all([fetchAssignments(), fetchSettings()]);
      setAssignments(list);
      setRuntimeSettings(cfg);
      if (list.length > 0) {
        const targetId =
          preferredId && list.some((a) => a.id === preferredId) ? preferredId : list[0].id;
        setActiveId(targetId);
        await refreshActiveAssignment(targetId);
      } else {
        clearActiveWorkspace();
      }
    },
    [clearActiveWorkspace, refreshActiveAssignment],
  );

  useEffect(() => {
    setUnauthorizedHandler(() => {
      clearPrefetchCache();
      void guestTeacher()
        .then((res) => {
          setCurrentUser(res.user);
          void bootstrap();
        })
        .catch(() => notify('失败', 'error'));
    });
    return () => setUnauthorizedHandler(null);
  }, [bootstrap]);

  useEffect(() => {
    bootstrap().catch(() => {
      setAuthChecked(true);
      notify('失败', 'error');
    });
  }, [bootstrap]);

  const currentSub = reviewQueue[reviewIdx] ?? reviewQueue[0] ?? null;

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

  const previewUrls = useMemo(
    () => reviewQueue.map((s) => s.pages[0]?.preview_url),
    [reviewQueue],
  );
  usePrefetchNext(previewUrls, reviewIdx, 2);

  const handleSelectAssignment = useCallback(
    async (aid: number) => {
      setActiveId(aid);
      setReviewIdx(0);
      setSelectedQuestionIdx(0);
      setReviewMode('paper');
      try {
        await refreshActiveAssignment(aid);
      } catch {
        notify('失败', 'error');
      }
    },
    [refreshActiveAssignment],
  );

  const handleOpenAssignment = useCallback(
    async (aid: number, targetPage: PageId) => {
      await handleSelectAssignment(aid);
      setPage(targetPage);
    },
    [handleSelectAssignment],
  );

  const handleCreateAssignment = async (payload: {
    title: string;
    course_name: string;
    total_score: number;
    roster?: Array<{ student_no: string; student_name: string }>;
    with_examples?: boolean;
  }): Promise<boolean> => {
    setBusy(true);
    try {
      const created = await createAssignment(payload);
      // 计组特殊优化：勾选时一键附带经典 4 题模板（CISC/RISC · Cache · 原码乘 · 图 3.13）
      if (payload.with_examples) {
        for (const q of COMPS_EXAMPLE_QUESTIONS) {
          await createQuestion(created.id, q);
        }
      }
      setAssignments(await fetchAssignments());
      setActiveId(created.id);
      setReviewIdx(0);
      setSelectedQuestionIdx(0);
      await refreshActiveAssignment(created.id);
      notify('成功', 'success');
      setPage('rubric');
      return true;
    } catch {
      notify('失败', 'error');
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
      roster_json?: Array<{ student_no: string; student_name: string; note?: string }>;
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
    } catch {
      notify('失败', 'error');
      return false;
    } finally {
      setBusy(false);
    }
  };

  const handleDeleteAssignment = async (assignmentId: number, title: string) => {
    setBusy(true);
    try {
      await deleteAssignment(assignmentId);
      const list = await fetchAssignments();
      setAssignments(list);
      if (activeId === assignmentId) {
        if (list.length > 0) {
          setActiveId(list[0].id);
          await refreshActiveAssignment(list[0].id);
        } else {
          clearActiveWorkspace();
        }
      }
      notify('成功', 'success');
    } catch {
      notify('失败', 'error');
    } finally {
      setBusy(false);
    }
  };

  const handleCreateQuestion = async (payload: QuestionPayload): Promise<boolean> => {
    if (!activeId) return false;
    setBusy(true);
    try {
      await createQuestion(activeId, payload);
      await refreshActiveAssignment(activeId);
      setAssignments(await fetchAssignments());
      setSelectedQuestionIdx((detail?.questions.length ?? 0));
      notify('成功', 'success');
      return true;
    } catch {
      notify('失败', 'error');
      return false;
    } finally {
      setBusy(false);
    }
  };

  const handleUpdateQuestion = async (questionId: number, payload: QuestionPayload) => {
    if (!activeId) return;
    setBusy(true);
    try {
      await updateQuestion(questionId, payload);
      await refreshActiveAssignment(activeId);
      setAssignments(await fetchAssignments());
      notify('成功', 'success');
    } catch {
      notify('失败', 'error');
    } finally {
      setBusy(false);
    }
  };

  // 删除本题标准参考图（保留采分清单与其他配置）
  const handleClearReferenceImage = async (question: QuestionItem) => {
    if (!activeId) return;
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
    } catch {
      notify('失败', 'error');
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
    } catch {
      notify('失败', 'error');
    } finally {
      setBusy(false);
    }
  };

  const handleRegradeAll = async (): Promise<void> => {
    if (!activeId) return;
    setBusy(true);
    try {
      const res = await regradeAllAssignment(activeId);
      const controller = new AbortController();
      inflightAbortRef.current?.abort();
      inflightAbortRef.current = controller;
      const [d, q, a, list] = await Promise.all([
        fetchAssignmentDetail(activeId, controller.signal),
        fetchReviewQueue(activeId, controller.signal),
        fetchAnalytics(activeId, controller.signal),
        fetchAssignments(controller.signal),
      ]);
      setDetail(d);
      setReviewQueue(q.items);
      setAnalytics(a);
      setAssignments(list);
      notify(`AI 复测完成 ${res.regraded_count} 份`, 'success');
    } catch {
      notify('失败', 'error');
    } finally {
      setBusy(false);
    }
  };

  const handleRegradeGrade = async (subId: number, gradeId: number, pageIndex: number): Promise<boolean> => {
    if (!activeId) return false;
    setBusy(true);
    try {
      await regradeGrade(subId, gradeId, pageIndex);
      const controller = new AbortController();
      inflightAbortRef.current?.abort();
      inflightAbortRef.current = controller;
      const [d, q] = await Promise.all([
        fetchAssignmentDetail(activeId, controller.signal),
        fetchReviewQueue(activeId, controller.signal),
      ]);
      setDetail(d);
      setReviewQueue(q.items);
      notify('成功', 'success');
      return true;
    } catch {
      notify('失败', 'error');
      return false;
    } finally {
      setBusy(false);
    }
  };

  // 一键 AI 复测（单份）：按最新题目要求重判当前学生的全部题目
  const handleRegradeCurrent = async (): Promise<void> => {
    if (!activeId || !currentSub) return;
    setBusy(true);
    try {
      await regradeSubmission(currentSub.id);
      const controller = new AbortController();
      inflightAbortRef.current?.abort();
      inflightAbortRef.current = controller;
      const [d, q] = await Promise.all([
        fetchAssignmentDetail(activeId, controller.signal),
        fetchReviewQueue(activeId, controller.signal),
      ]);
      setDetail(d);
      setReviewQueue(q.items);
      notify('本份 AI 复测完成', 'success');
    } catch {
      notify('失败', 'error');
    } finally {
      setBusy(false);
    }
  };

  // 一键 AI 分析采分点：题目/标准答案/（可选）参考图 → 清单草案，
  // 回填题目与标准页清单编辑器（不落库，随「保存修改」生效）。
  const handleAnalyzeRubric = async (
    payload: RubricAnalyzePayload,
  ): Promise<RubricAnalyzeResult | null> => {
    try {
      const res = await analyzeRubric(payload);
      notify(`采分点分析完成（${res.checklist_items.length} 项）`, 'success');
      return res;
    } catch {
      notify('失败', 'error');
      return null;
    }
  };

  const handleReverseRubric = async (
    question: QuestionItem,
    file: File,
    overrides?: Partial<QuestionPayload>,
  ) => {
    if (!activeId) return;
    setBusy(true);
    try {
      const slim = await slimImageBeforeUpload(file, 2560);
      const capabilityTier = overrides?.capability_tier ?? question.capability_tier;
      const res = await reverseRubricImage(capabilityTier, slim.file);
      // 参考图只补位不覆盖：清单/验算插件/参数已配置时保留教师编辑，
      // 仅为空时填充题型预置草案（推导清单交给「AI 分析采分点」）。
      const keepChecklist =
        question.checklist_items_json.length > 0
          ? question.checklist_items_json
          : res.checklist_items;
      const keepPlugin = question.verifier_plugin ?? res.verifier_plugin;
      const keepParams =
        Object.keys(question.verifier_params_json || {}).length > 0
          ? question.verifier_params_json
          : Object.keys(res.verifier_params || {}).length > 0
            ? res.verifier_params
            : question.verifier_params_json;
      await updateQuestion(question.id, {
        order_index: overrides?.order_index ?? question.order_index,
        question_no: overrides?.question_no ?? question.question_no,
        title: overrides?.title ?? question.title,
        capability_tier: capabilityTier,
        max_score: overrides?.max_score ?? question.max_score,
        reference_image_id: res.reference_image_id,
        diagram_as_scoring_point:
          overrides?.diagram_as_scoring_point ?? question.diagram_as_scoring_point,
        standard_answer: overrides?.standard_answer ?? question.standard_answer,
        verifier_plugin: keepPlugin,
        verifier_params_json: keepParams,
        checklist_items_json: keepChecklist,
        custom_prompt: overrides?.custom_prompt ?? question.custom_prompt,
      });
      await refreshActiveAssignment(activeId);
      notify('成功', 'success');
    } catch {
      notify('失败', 'error');
    } finally {
      setBusy(false);
    }
  };

  // 批量初评：边跑边轮询后端进度，前端展示进度条（含当前学生/题目）
  const runGradingWithProgress = useCallback(async (aid: number) => {
    setGradingProgress({
      assignment_id: aid,
      running: true,
      total: 0,
      processed: 0,
      failed: 0,
      current_student: '',
      current_question: '',
    });
    const timer = window.setInterval(() => {
      void fetchGradeProgress(aid)
        .then((p) => setGradingProgress(p))
        .catch(() => undefined);
    }, 700);
    try {
      await triggerGrading(aid);
    } finally {
      window.clearInterval(timer);
      const final = await fetchGradeProgress(aid).catch(() => null);
      if (final) setGradingProgress(final);
      window.setTimeout(() => setGradingProgress(null), 1200);
    }
  }, []);

  // 单张瘦身上传（单学生 / 批量上传共用）：按全局序号推改进度并产出瘦身日志条目。
  const uploadFilesWithProgress = async (
    files: File[],
    startOffset: number,
    totalCount: number,
    newLogs: UploadLogItem[],
  ): Promise<number[]> => {
    const assetIds: number[] = [];
    for (const [i, f] of files.entries()) {
      const slim: SlimmedImageResult = await slimImageBeforeUpload(f, 2560);
      const uploaded = await uploadHomeworkImage(slim.file, (p) => {
        setUploadProgress({
          current: startOffset + i + p / 100,
          total: totalCount,
          percent: Math.round(((startOffset + i + p / 100) / totalCount) * 100),
        });
      });
      assetIds.push(uploaded.asset_id);
      const origMb = (slim.originalSize / 1024 / 1024).toFixed(2);
      const slimKb = (slim.slimmedSize / 1024).toFixed(0);
      newLogs.push({
        id: ++uploadLogSeq,
        name: f.name,
        info: `${origMb}MB → ${slimKb}KB (${slim.mimeType}, 节省 ${slim.savedPercent})${uploaded.deduplicated ? ' · 已去重复用' : ''}`,
      });
    }
    return assetIds;
  };

  const handleUploadHomework = async (
    studentNo: string,
    studentName: string,
    files: File[],
    autoGrade: boolean,
  ): Promise<boolean> => {
    if (files.length === 0 || !activeId) return false;
    setBusy(true);
    setUploadProgress({ current: 0, total: files.length, percent: 0 });
    try {
      const newLogs: UploadLogItem[] = [];
      const assetIds = await uploadFilesWithProgress(files, 0, files.length, newLogs);
      setUploadProgress({ current: files.length, total: files.length, percent: 100 });
      await createSubmission(activeId, studentNo, studentName, assetIds);
      setUploadLogs((prev) => [...newLogs, ...prev]);
      // 先刷新提交列表（判分进行中也能看到新提交），再执行初评
      await refreshActiveAssignment(activeId);
      setAssignments(await fetchAssignments());
      if (autoGrade) {
        await runGradingWithProgress(activeId);
      }
      await refreshActiveAssignment(activeId);
      setAssignments(await fetchAssignments());
      notify('成功', 'success');
      return true;
    } catch {
      notify('失败', 'error');
      return false;
    } finally {
      setBusy(false);
      window.setTimeout(() => setUploadProgress(null), 800);
    }
  };

  // 批量上传：多张照片按学号分组绑定到不同学生，逐份排队上传建提交；
  // 勾选自动初评时全部完成后对全班一键判分。
  const handleBatchUploadHomework = async (
    groups: Array<{ student_no: string; student_name: string; files: File[] }>,
    autoGrade: boolean,
  ): Promise<boolean> => {
    if (groups.length === 0 || !activeId) return false;
    const totalCount = groups.reduce((acc, g) => acc + g.files.length, 0);
    setBusy(true);
    setUploadProgress({ current: 0, total: totalCount, percent: 0 });
    try {
      const newLogs: UploadLogItem[] = [];
      let done = 0;
      for (const g of groups) {
        const assetIds = await uploadFilesWithProgress(g.files, done, totalCount, newLogs);
        done += g.files.length;
        await createSubmission(activeId, g.student_no, g.student_name, assetIds);
      }
      setUploadProgress({ current: totalCount, total: totalCount, percent: 100 });
      setUploadLogs((prev) => [...newLogs, ...prev]);
      // 先刷新提交列表（判分进行中也能看到新提交），再一键判分
      await refreshActiveAssignment(activeId);
      setAssignments(await fetchAssignments());
      if (autoGrade) {
        await runGradingWithProgress(activeId);
      }
      await refreshActiveAssignment(activeId);
      setAssignments(await fetchAssignments());
      notify('成功', 'success');
      return true;
    } catch {
      notify('失败', 'error');
      return false;
    } finally {
      setBusy(false);
      window.setTimeout(() => setUploadProgress(null), 800);
    }
  };

  // 收图页保存学生名单：导入 / 更新本任务的班级名单（批量上传按名单绑定学生）。
  const handleSaveRoster = async (
    roster: Array<{ student_no: string; student_name: string }>,
  ): Promise<boolean> => {
    if (!activeId || !detail) return false;
    return handleUpdateAssignment(activeId, {
      title: detail.title,
      course_name: detail.course_name,
      total_score: detail.total_score,
      roster_json: roster,
    });
  };

  // Excel / CSV 名单解析：返回去重草案，由收图页名单弹窗回填合并、教师确认保存。
  const handleImportRosterFile = async (
    file: File,
  ): Promise<Array<{ student_no: string; student_name: string }>> => {
    if (!activeId) return [];
    const res = await importRoster(activeId, file);
    notify(`解析到 ${res.count} 名学生`, 'success');
    return res.roster_json;
  };

  const handleTriggerGrading = async () => {
    if (!activeId) return;
    setBusy(true);
    try {
      await runGradingWithProgress(activeId);
      await refreshActiveAssignment(activeId);
      setAssignments(await fetchAssignments());
      notify('成功', 'success');
    } catch {
      notify('失败', 'error');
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
    } catch {
      notify('失败', 'error');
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
      notify('失败', 'error');
    } finally {
      setBusy(false);
    }
  }, [activeId, checklistEdits, currentSub, scoreEdits, teacherComment]);

  const handleSaveSettings = async (newLlmKey: string): Promise<boolean> => {
    if (!runtimeSettings) return false;
    setBusy(true);
    try {
      const payload: Partial<RuntimeSettings> = {
        ocr_prompt: runtimeSettings.ocr_prompt,
        llm_api_base_url: runtimeSettings.llm_api_base_url,
        llm_api_key: newLlmKey.trim() ? newLlmKey : '',
        llm_model_name: runtimeSettings.llm_model_name,
        image_lossless_slim_enabled: runtimeSettings.image_lossless_slim_enabled,
      };
      const saved = await saveSettings(payload);
      setRuntimeSettings(saved);
      notify('成功', 'success');
      return true;
    } catch {
      notify('失败', 'error');
      return false;
    } finally {
      setBusy(false);
    }
  };

  // 连通性探测不动全局 busy，避免整页表单被禁用造成闪烁；按钮自身的加载态由 SettingsPage 维护。
  const handleTestOcr = async () => {
    try {
      const probe = await testOcrConnection();
      notify(probe.ok ? '成功' : '失败', probe.ok ? 'success' : 'error');
    } catch {
      notify('失败', 'error');
    }
  };

  const handleTestLlm = async (): Promise<string[]> => {
    try {
      const probe = await testLlmConnection();
      notify(probe.ok ? '成功' : '失败', probe.ok ? 'success' : 'error');
      return probe.models ?? [];
    } catch {
      notify('失败', 'error');
      return [];
    }
  };

  if (!authChecked) {
    return (
      <div className="grid min-h-screen place-items-center bg-slate-50 text-sm text-slate-500">
        正在校验教师登录状态…
      </div>
    );
  }

  if (!currentUser) {
    return (
      <div className="grid min-h-screen place-items-center bg-slate-50 p-4 text-sm text-slate-500">
        正在准备工作台…
        <ToastViewport toasts={toasts} />
      </div>
    );
  }

  const pendingCount = detail?.pending_review_count ?? 0;

  return (
    <div className="flex min-h-screen bg-slate-50 text-slate-900">
      <Sidebar
        page={page}
        onNavigate={setPage}
        collapsed={sidebarCollapsed}
        onToggleCollapse={() => setSidebarCollapsed((c) => !c)}
        detail={detail}
        currentUser={currentUser}
      />

      <div className="flex min-w-0 flex-1 flex-col">
        <Header
          page={page}
          assignments={assignments}
          activeId={activeId}
          onSelectAssignment={(id) => void handleSelectAssignment(id)}
          onGoReview={() => setPage('review')}
          pendingCount={pendingCount}
        />

        <ToastViewport toasts={toasts} />

        <main className={page === 'review' ? 'min-w-0 flex-1' : 'min-w-0 flex-1 px-6 py-5'}>
          <Suspense
            fallback={<div className="p-6 text-sm text-slate-500">正在加载页面…</div>}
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
              onCreateQuestion={handleCreateQuestion}
              onUpdateQuestion={handleUpdateQuestion}
              onDeleteQuestion={handleDeleteQuestion}
              onReverseRubric={handleReverseRubric}
              onAnalyzeRubric={handleAnalyzeRubric}
              onClearReferenceImage={handleClearReferenceImage}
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
            />
          )}
          </Suspense>
        </main>
      </div>
    </div>
  );
}
