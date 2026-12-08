import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  AnalyticsResponse,
  AssignmentDetail,
  AssignmentSummary,
  L3CheckItem,
  QuestionItem,
  QuestionPayload,
  RuntimeSettings,
  SubmissionDetail,
  TeacherProfile,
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
  fetchReviewQueue,
  fetchSettings,
  guestTeacher,
  reverseRubricImage,
  saveSettings,
  seed408Demo,
  setUnauthorizedHandler,
  testLlmConnection,
  testOcrConnection,
  triggerGrading,
  updateQuestion,
  uploadHomeworkImage,
} from './api/client';
import { Header } from './components/Header';
import { Sidebar } from './components/Sidebar';
import { clearPrefetchCache, usePrefetchNext } from './hooks/usePrefetchNext';
import { AnalyticsPage } from './pages/AnalyticsPage';
import { OverviewPage } from './pages/OverviewPage';
import { ReviewPage } from './pages/ReviewPage';
import { RubricPage } from './pages/RubricPage';
import { SettingsPage } from './pages/SettingsPage';
import { UploadPage } from './pages/UploadPage';
import { PageId, ReviewMode, UploadLogItem } from './types';
import { SlimmedImageResult, slimImageBeforeUpload } from './utils/imageSlimmer';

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
  const [statusMsg, setStatusMsg] = useState('');
  const [busy, setBusy] = useState(false);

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
        .catch(() => setStatusMsg('重建访客会话失败'));
    });
    return () => setUnauthorizedHandler(null);
  }, [bootstrap]);

  useEffect(() => {
    bootstrap().catch((err) => {
      setAuthChecked(true);
      setStatusMsg(`加载失败：${(err as Error).message}`);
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
      } catch (err) {
        setStatusMsg(`切换任务失败：${(err as Error).message}`);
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
  }): Promise<boolean> => {
    setBusy(true);
    try {
      const created = await createAssignment(payload);
      setAssignments(await fetchAssignments());
      setActiveId(created.id);
      setReviewIdx(0);
      setSelectedQuestionIdx(0);
      await refreshActiveAssignment(created.id);
      setStatusMsg(`已创建作业任务「${created.title}」。`);
      setPage('rubric');
      return true;
    } catch (err) {
      setStatusMsg(`创建任务失败：${(err as Error).message}`);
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
      setStatusMsg(`已删除作业任务「${title}」。`);
    } catch (err) {
      setStatusMsg(`删除任务失败：${(err as Error).message}`);
    } finally {
      setBusy(false);
    }
  };

  const handleSeedDemo = async () => {
    setBusy(true);
    try {
      const created = await seed408Demo();
      setActiveId(created.id);
      setReviewIdx(0);
      setSelectedQuestionIdx(0);
      setAssignments(await fetchAssignments());
      await refreshActiveAssignment(created.id);
      setStatusMsg('已导入《计算机组成原理》(408) 示例任务。');
    } catch (err) {
      setStatusMsg(`导入示例失败：${(err as Error).message}`);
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
      setStatusMsg(`已添加题目「${payload.question_no} · ${payload.title}」。`);
      return true;
    } catch (err) {
      setStatusMsg(`新增题目失败：${(err as Error).message}`);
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
      setStatusMsg(`已保存题目「${payload.question_no}」的评分标准。`);
    } catch (err) {
      setStatusMsg(`保存题目失败：${(err as Error).message}`);
    } finally {
      setBusy(false);
    }
  };

  const handleDeleteQuestion = async (questionId: number, title: string) => {
    if (!activeId) return;
    setBusy(true);
    try {
      await deleteQuestion(questionId);
      await refreshActiveAssignment(activeId);
      setAssignments(await fetchAssignments());
      setStatusMsg(`已删除题目「${title}」。`);
    } catch (err) {
      setStatusMsg(`删除题目失败：${(err as Error).message}`);
    } finally {
      setBusy(false);
    }
  };

  const handleReverseRubric = async (question: QuestionItem, file: File) => {
    if (!activeId) return;
    setBusy(true);
    try {
      const slim = await slimImageBeforeUpload(file, 2560);
      const res = await reverseRubricImage(question.capability_tier, slim.file);
      await updateQuestion(question.id, {
        order_index: question.order_index,
        question_no: question.question_no,
        title: question.title,
        capability_tier: question.capability_tier,
        max_score: question.max_score,
        reference_image_id: res.reference_image_id,
        diagram_as_scoring_point: question.diagram_as_scoring_point,
        verifier_plugin: res.verifier_plugin ?? question.verifier_plugin,
        verifier_params_json:
          Object.keys(res.verifier_params || {}).length > 0
            ? res.verifier_params
            : question.verifier_params_json,
        checklist_items_json:
          res.checklist_items.length > 0 ? res.checklist_items : question.checklist_items_json,
        custom_prompt: question.custom_prompt,
      });
      await refreshActiveAssignment(activeId);
      setStatusMsg(`已上传标准参考图并更新采分清单：${res.note}`);
    } catch (err) {
      setStatusMsg(`标准图处理失败：${(err as Error).message}`);
    } finally {
      setBusy(false);
    }
  };

  const handleUploadHomework = async (
    studentNo: string,
    studentName: string,
    files: File[],
    autoGrade: boolean,
  ): Promise<boolean> => {
    if (files.length === 0 || !activeId) return false;
    setBusy(true);
    try {
      const assetIds: number[] = [];
      const newLogs: UploadLogItem[] = [];
      for (const f of files) {
        const slim: SlimmedImageResult = await slimImageBeforeUpload(f, 2560);
        const uploaded = await uploadHomeworkImage(slim.file);
        assetIds.push(uploaded.asset_id);
        const origMb = (slim.originalSize / 1024 / 1024).toFixed(2);
        const slimKb = (slim.slimmedSize / 1024).toFixed(0);
        newLogs.push({
          id: ++uploadLogSeq,
          name: f.name,
          info: `${origMb}MB → ${slimKb}KB (${slim.mimeType}, 节省 ${slim.savedPercent})${uploaded.deduplicated ? ' · 已去重复用' : ''}`,
        });
      }
      await createSubmission(activeId, studentNo, studentName, assetIds);
      setUploadLogs((prev) => [...newLogs, ...prev]);
      if (autoGrade) {
        await triggerGrading(activeId);
      }
      await refreshActiveAssignment(activeId);
      setAssignments(await fetchAssignments());
      setStatusMsg(
        autoGrade
          ? `已上传 ${studentName} 的答卷并完成初评。`
          : `已上传 ${studentName} 的答卷。`,
      );
      return true;
    } catch (err) {
      setStatusMsg(`上传或初评失败：${(err as Error).message}`);
      return false;
    } finally {
      setBusy(false);
    }
  };

  const handleTriggerGrading = async () => {
    if (!activeId) return;
    setBusy(true);
    try {
      const res = await triggerGrading(activeId);
      await refreshActiveAssignment(activeId);
      setAssignments(await fetchAssignments());
      setStatusMsg(`已完成批量初评，共处理 ${res.processed_count} 份答卷。`);
    } catch (err) {
      setStatusMsg(`批量初评失败：${(err as Error).message}`);
    } finally {
      setBusy(false);
    }
  };

  const handleDeleteSubmission = async (submissionId: number, studentName: string) => {
    if (!activeId) return;
    setBusy(true);
    try {
      await deleteSubmission(submissionId);
      await refreshActiveAssignment(activeId);
      setAssignments(await fetchAssignments());
      setReviewIdx(0);
      setStatusMsg(`已删除 ${studentName} 的提交记录。`);
    } catch (err) {
      setStatusMsg(`删除提交失败：${(err as Error).message}`);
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
      setStatusMsg(`已完成 ${currentSub.student_name}（${currentSub.student_no}）的人工终审确认。`);
    } catch (err) {
      if ((err as Error).name === 'AbortError') return;
      setStatusMsg(`终审提交失败：${(err as Error).message}`);
    } finally {
      setBusy(false);
    }
  }, [activeId, checklistEdits, currentSub, scoreEdits, teacherComment]);

  const handleSaveSettings = async (
    newOcrToken: string,
    newLlmKey: string,
  ): Promise<boolean> => {
    if (!runtimeSettings) return false;
    setBusy(true);
    try {
      const payload: Partial<RuntimeSettings> = {
        paddleocr_vl_base_url: runtimeSettings.paddleocr_vl_base_url,
        paddleocr_vl_token: newOcrToken.trim() ? newOcrToken : '',
        paddleocr_vl_mock_mode: runtimeSettings.paddleocr_vl_mock_mode,
        paddleocr_vl_use_orientation: runtimeSettings.paddleocr_vl_use_orientation,
        paddleocr_vl_use_unwarping: runtimeSettings.paddleocr_vl_use_unwarping,
        llm_api_base_url: runtimeSettings.llm_api_base_url,
        llm_api_key: newLlmKey.trim() ? newLlmKey : '',
        llm_model_name: runtimeSettings.llm_model_name,
        llm_mock_mode: runtimeSettings.llm_mock_mode,
        image_lossless_slim_enabled: runtimeSettings.image_lossless_slim_enabled,
      };
      const saved = await saveSettings(payload);
      setRuntimeSettings(saved);
      setStatusMsg('已保存服务配置。');
      return true;
    } catch (err) {
      setStatusMsg(`保存配置失败：${(err as Error).message}`);
      return false;
    } finally {
      setBusy(false);
    }
  };

  const handleTestOcr = async () => {
    setBusy(true);
    try {
      const probe = await testOcrConnection();
      setStatusMsg(`OCR 连通性检测：${probe.detail}（${probe.endpoint}）`);
    } catch (err) {
      setStatusMsg(`OCR 连通性检测失败：${(err as Error).message}`);
    } finally {
      setBusy(false);
    }
  };

  const handleTestLlm = async () => {
    setBusy(true);
    try {
      const probe = await testLlmConnection();
      setStatusMsg(`大模型连通性检测：${probe.detail}（${probe.endpoint}）`);
    } catch (err) {
      setStatusMsg(`大模型连通性检测失败：${(err as Error).message}`);
    } finally {
      setBusy(false);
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
        {statusMsg || '正在准备工作台…'}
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

        {statusMsg && (
          <div className="border-b border-indigo-200 bg-indigo-50 px-6 py-2.5 text-sm text-indigo-900">
            <div className="flex items-center justify-between gap-4">
              <span>{statusMsg}</span>
              <button
                type="button"
                onClick={() => setStatusMsg('')}
                className="shrink-0 font-medium text-indigo-700 hover:text-indigo-900"
              >
                关闭
              </button>
            </div>
          </div>
        )}

        <main className={page === 'review' ? 'min-w-0 flex-1' : 'min-w-0 flex-1 px-6 py-5'}>
          {page === 'overview' && (
            <OverviewPage
              assignments={assignments}
              activeId={activeId}
              busy={busy}
              onCreateAssignment={handleCreateAssignment}
              onSeedDemo={handleSeedDemo}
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
              onGoOverview={() => setPage('overview')}
            />
          )}

          {page === 'upload' && (
            <UploadPage
              detail={detail}
              submissions={reviewQueue}
              uploadLogs={uploadLogs}
              busy={busy}
              onUploadHomework={handleUploadHomework}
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
        </main>
      </div>
    </div>
  );
}
