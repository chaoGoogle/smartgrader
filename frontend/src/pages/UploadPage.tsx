import React, { useEffect, useMemo, useRef, useState } from 'react';
import { Button, Card, Empty, Input, Modal, Popconfirm, Progress, Select, Table, Tag, Upload } from 'antd';
import { InboxOutlined } from '@ant-design/icons';
import type { ColumnsType } from 'antd/es/table';
import {
  AssignmentDetail,
  GradeProgress,
  RosterEntry,
  SubmissionDetail,
  UploadProgressState,
} from '../api/client';
import { EmptyState } from '../components/EmptyState';
import { GlassButton, GlassTabs } from '../components/liquid-glass';
import { Checkbox } from '../components/liquid-glass/controls/Checkbox';
import { UploadLogItem } from '../types';
import {
  buildGradeClassTree,
  buildRosterMap,
  formatRosterText,
  formatStudentClassLabel,
  matchStudentNoFromFilename,
  parseRosterText,
  preserveRosterNotes,
} from '../utils/roster';

const IMAGE_EXT_RE = /\.(jpe?g|png|webp|bmp|gif)$/i;
const HEIC_EXT_RE = /\.(heic|heif)$/i;

interface UploadPageProps {
  detail: AssignmentDetail | null;
  submissions: SubmissionDetail[];
  uploadLogs: UploadLogItem[];
  uploadProgress: UploadProgressState | null;
  gradingProgress: GradeProgress | null;
  busy: boolean;
  aiAvailable?: boolean;
  aiUnavailableReason?: string;
  onUploadHomework: (
    studentNo: string,
    studentName: string,
    files: File[],
    autoGrade: boolean,
    mode?: 'replace' | 'append',
  ) => Promise<boolean>;
  onBatchUploadHomework: (
    groups: Array<{ student_no: string; student_name: string; files: File[]; mode?: 'replace' | 'append' }>,
    autoGrade: boolean,
  ) => Promise<{ ok: boolean; failedStudentNos: string[] }>;
  onSaveRoster: (roster: RosterEntry[]) => Promise<boolean>;
  onImportRosterFile: (file: File) => Promise<RosterEntry[]>;
  onTriggerGrading: () => Promise<void>;
  onDeleteSubmission: (submissionId: number, studentName: string) => Promise<void>;
  onOpenReviewForStudent: (submissionId: number) => void;
  onGoOverview: () => void;
}

type UploadMode = 'single' | 'batch';

/** 批量上传待处理照片：绑定学生前停留在队列中，可按文件名学号自动匹配。 */
interface PendingPhoto {
  key: string;
  file: File;
  studentNo: string;
  studentName: string;
  matched: boolean;
}

export function UploadPage({
  detail,
  submissions,
  uploadLogs,
  uploadProgress,
  gradingProgress,
  busy,
  aiAvailable = true,
  aiUnavailableReason = 'AI 服务未连通，请先在引擎设置检查连通性',
  onUploadHomework,
  onBatchUploadHomework,
  onSaveRoster,
  onImportRosterFile,
  onTriggerGrading,
  onDeleteSubmission,
  onOpenReviewForStudent,
  onGoOverview,
}: UploadPageProps): React.ReactElement {
  const [studentNo, setStudentNo] = useState('');
  const [studentName, setStudentName] = useState('');
  const [autoGrade, setAutoGrade] = useState(true);
  const [localError, setLocalError] = useState('');
  const [uploadMode, setUploadMode] = useState<UploadMode>('single');
  const [pending, setPending] = useState<PendingPhoto[]>([]);
  const pendingSeqRef = useRef(0);
  const [rosterModalOpen, setRosterModalOpen] = useState(false);
  const [rosterDraft, setRosterDraft] = useState('');
  const [rosterDefaultGrade, setRosterDefaultGrade] = useState('');
  const [rosterDefaultClass, setRosterDefaultClass] = useState('');
  const [rosterError, setRosterError] = useState('');
  const [rosterImporting, setRosterImporting] = useState(false);
  // 年级 -> 同年级班级 级联筛选状态
  const [selectedGrade, setSelectedGrade] = useState<string>('all');
  const [selectedClass, setSelectedClass] = useState<string>('all');
  const [conflictModal, setConflictModal] = useState<{
    kind: 'single' | 'batch';
    studentLabels: string[];
    onChoose: (mode: 'append' | 'replace') => void;
  } | null>(null);
  const mountedRef = useRef(true);
  const rosterImportSeqRef = useRef(0);
  const rosterDefaultGradeRef = useRef(rosterDefaultGrade);
  rosterDefaultGradeRef.current = rosterDefaultGrade;
  const rosterDefaultClassRef = useRef(rosterDefaultClass);
  rosterDefaultClassRef.current = rosterDefaultClass;

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      rosterImportSeqRef.current += 1;
    };
  }, []);

  // 切换作业任务时自动清空待上传队列、筛选、弹窗与错误提示，防止跨作业误传
  useEffect(() => {
    setPending([]);
    setLocalError('');
    setStudentNo('');
    setStudentName('');
    setSelectedGrade('all');
    setSelectedClass('all');
    setConflictModal(null);
    setRosterModalOpen(false);
    rosterImportSeqRef.current += 1;
    setRosterImporting(false);
  }, [detail?.id]);

  const submittedNoSet = useMemo(
    () => new Set(submissions.map((s) => s.student_no.trim().toLowerCase())),
    [submissions],
  );

  const rosterMap = useMemo(
    () => buildRosterMap(detail?.roster_json ?? []),
    [detail?.roster_json],
  );
  const gradeClassTree = useMemo(
    () => buildGradeClassTree(detail?.roster_json ?? []),
    [detail?.roster_json],
  );
  const availableClasses = useMemo(() => {
    if (selectedGrade === 'all') return gradeClassTree.allClasses;
    return gradeClassTree.classesByGrade[selectedGrade] ?? [];
  }, [gradeClassTree, selectedGrade]);

  useEffect(() => {
    if (selectedGrade !== 'all' && !gradeClassTree.grades.includes(selectedGrade)) {
      setSelectedGrade('all');
      setSelectedClass('all');
    } else if (selectedClass !== 'all' && !availableClasses.includes(selectedClass)) {
      setSelectedClass('all');
    }
  }, [gradeClassTree.grades, availableClasses, selectedGrade, selectedClass]);

  const handleGradeFilterChange = (nextGrade: string) => {
    setSelectedGrade(nextGrade);
    if (nextGrade === 'all') {
      setSelectedClass('all');
    } else {
      const allowed = gradeClassTree.classesByGrade[nextGrade] ?? [];
      if (selectedClass !== 'all' && !allowed.includes(selectedClass)) {
        setSelectedClass('all');
      }
    }
  };

  const matchesGradeClass = (sno: string): boolean => {
    if (selectedGrade === 'all' && selectedClass === 'all') return true;
    const entry = rosterMap.get(sno.trim().toLowerCase());
    if (selectedGrade !== 'all' && (entry?.grade ?? '').trim() !== selectedGrade) return false;
    if (selectedClass !== 'all' && (entry?.class_name ?? '').trim() !== selectedClass) return false;
    return true;
  };

  // 学生索引：已提交 > 名单/缺交，供搜索选择与批量绑定；按学号大小写归一化去重，同名学号以已提交姓名为准。
  const studentIndex = useMemo(() => {
    const map = new Map<string, string>();
    const seenLower = new Set<string>();
    if (!detail) return map;
    const add = (no: string, name: string) => {
      const norm = no.trim().toLowerCase();
      if (!norm || seenLower.has(norm)) return;
      seenLower.add(norm);
      map.set(no, name);
    };
    for (const s of submissions) add(s.student_no, s.student_name);
    for (const m of detail.missing_students) add(m.student_no, m.student_name);
    for (const r of detail.roster_json) add(r.student_no, r.student_name);
    return map;
  }, [detail, submissions]);

  const studentOptions = useMemo(
    () =>
      [...studentIndex.entries()]
        .filter(([no]) => matchesGradeClass(no))
        .sort((a, b) => a[0].localeCompare(b[0]))
        .map(([no, name]) => {
          const clsLabel = formatStudentClassLabel(rosterMap.get(no.trim().toLowerCase()));
          return {
            value: no,
            label: clsLabel ? `${name} (${no}) · ${clsLabel}` : `${name} (${no})`,
          };
        }),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [studentIndex, rosterMap, selectedGrade, selectedClass],
  );

  const filteredMissingStudents = useMemo(
    () => (detail?.missing_students ?? []).filter((m) => matchesGradeClass(m.student_no)),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [detail?.missing_students, rosterMap, selectedGrade, selectedClass],
  );

  const filteredSubmissions = useMemo(
    () => submissions.filter((s) => matchesGradeClass(s.student_no)),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [submissions, rosterMap, selectedGrade, selectedClass],
  );

  const filterStudentOption = (input: string, option?: { value?: string; label?: string }) => {
    const q = input.trim().toLowerCase();
    if (!q) return true;
    return (
      (option?.label ?? '').toLowerCase().includes(q) ||
      (option?.value ?? '').toLowerCase().includes(q)
    );
  };

  // 补导或更新花名册后，自动为待上传队列中尚未绑定学生的照片重跑学号匹配
  useEffect(() => {
    if (studentIndex.size === 0) return;
    const knownNos = new Set<string>(studentIndex.keys());
    setPending((prev) => {
      let changed = false;
      const next = prev.map((item) => {
        if (item.studentNo) return item;
        const autoNo = matchStudentNoFromFilename(item.file.name, knownNos);
        if (!autoNo) return item;
        changed = true;
        return {
          ...item,
          studentNo: autoNo,
          studentName: studentIndex.get(autoNo) || '',
          matched: true,
        };
      });
      return changed ? next : prev;
    });
  }, [studentIndex]);

  // 待上传队列按学号分组：确认批量上传时每组创建一个学生提交。
  const batchGroups = useMemo(() => {
    const map = new Map<string, { student_no: string; student_name: string; files: File[] }>();
    for (const p of pending) {
      if (!p.studentNo) continue;
      const g =
        map.get(p.studentNo) ||
        { student_no: p.studentNo, student_name: p.studentName, files: [] };
      g.files.push(p.file);
      map.set(p.studentNo, g);
    }
    return [...map.values()];
  }, [pending]);
  const unboundCount = pending.filter((p) => !p.studentNo).length;

  const columns = useMemo<ColumnsType<SubmissionDetail>>(
    () => [
      { title: '学号', dataIndex: 'student_no', key: 'student_no', render: (v: string) => <span className="font-mono">{v}</span> },
      { title: '姓名', dataIndex: 'student_name', key: 'student_name', render: (v: string) => <span className="font-medium text-slate-900">{v}</span> },
      ...(gradeClassTree.hasClassification
        ? [
            {
              title: '年级 / 班级',
              key: 'grade_class',
              render: (_v: unknown, s: SubmissionDetail) => {
                const lbl = formatStudentClassLabel(rosterMap.get(s.student_no.trim().toLowerCase()));
                return lbl ? (
                  <Tag color="geekblue" className="!mr-0">
                    {lbl}
                  </Tag>
                ) : (
                  <span className="text-xs text-slate-400">未分类</span>
                );
              },
            },
          ]
        : []),
      { title: '页数', key: 'pages', render: (_v, s) => `${s.pages.length} 页` },
      {
        title: '状态',
        key: 'status',
        render: (_v, s) => {
          if (s.review_status === 'teacher_confirmed') return <Tag color="success">已终审</Tag>;
          if (s.review_status === 'ai_draft') return <Tag color="warning">待复核</Tag>;
          if (s.review_status === 'ocr_failed') return <Tag color="error">OCR 失败</Tag>;
          return <Tag color="default">待初评</Tag>;
        },
      },
      {
        title: '初评 / 终审分',
        key: 'score',
        render: (_v, s) =>
          s.review_status === 'teacher_confirmed' && s.final_total !== null
            ? `${s.final_total} 分`
            : s.review_status === 'pending_ocr' || s.review_status === 'ocr_failed'
              ? '--'
              : `${s.ai_draft_total} 分（初评）`,
      },
      {
        title: '操作',
        key: 'actions',
        align: 'right',
        render: (_v, s) => (
          <div className="flex items-center justify-end gap-2">
            <Button size="small" onClick={() => onOpenReviewForStudent(s.id)}>
              查看复核
            </Button>
            <Popconfirm
              title={`确认删除「${s.student_name}」的答卷？`}
              description="删除后将同时清空该生的所有分题评分与评语，且无法恢复。"
              okText="确认删除"
              cancelText="取消"
              okButtonProps={{ danger: true }}
              onConfirm={() => void onDeleteSubmission(s.id, s.student_name)}
            >
              <Button size="small" danger disabled={busy}>
                删除
              </Button>
            </Popconfirm>
          </div>
        ),
      },
    ],
    [busy, gradeClassTree.hasClassification, onDeleteSubmission, onOpenReviewForStudent, rosterMap],
  );

  if (!detail) {
    return (
      <EmptyState
        title="尚未选择作业任务"
        description="请先在任务总览中新建或选择一个作业任务，再上传学生答卷。"
        actionLabel="前往任务总览"
        onAction={onGoOverview}
      />
    );
  }

  const effectiveAutoGrade = aiAvailable && autoGrade;

  const executeSingleUpload = async (
    cleanedNo: string,
    cleanedName: string,
    files: File[],
    mode: 'replace' | 'append',
  ) => {
    const ok = await onUploadHomework(cleanedNo, cleanedName, files, effectiveAutoGrade, mode);
    if (ok) {
      setStudentNo('');
      setStudentName('');
    }
  };

  const handleFiles = async (files: File[]) => {
    if (files.length === 0 || busy) return;
    if (files.some((f) => HEIC_EXT_RE.test(f.name))) {
      setLocalError('暂不支持 iPhone HEIC/HEIF 原图格式，请先在相册/设置中转为 JPG 或 PNG 后上传');
      return;
    }
    const cleanedNo = studentNo.trim();
    const cleanedName = studentName.trim();
    if (!cleanedNo || !cleanedName) {
      setLocalError('请先选择或填写学号和姓名（也可在下方名单点击缺交学生快速填入）');
      return;
    }
    setLocalError('');
    const sorted = [...files].sort((a, b) => a.name.localeCompare(b.name, undefined, { numeric: true }));
    if (submittedNoSet.has(cleanedNo.toLowerCase())) {
      setConflictModal({
        kind: 'single',
        studentLabels: [`${cleanedName} (${cleanedNo})`],
        onChoose: (mode) => {
          setConflictModal(null);
          void executeSingleUpload(cleanedNo, cleanedName, sorted, mode);
        },
      });
      return;
    }
    await executeSingleUpload(cleanedNo, cleanedName, sorted, 'replace');
  };

  // 批量模式：照片按文件名自然序进入待上传队列，按学号自动匹配名单学生（支持字母+数字学号）。
  const addPendingFiles = (files: File[]) => {
    const heicFiles = files.filter((f) => HEIC_EXT_RE.test(f.name));
    const validFiles = files
      .filter((f) => !HEIC_EXT_RE.test(f.name))
      .sort((a, b) => a.name.localeCompare(b.name, undefined, { numeric: true }));
    if (heicFiles.length > 0) {
      setLocalError(`已跳过 ${heicFiles.length} 个不支持的 HEIC/HEIF 文件，请先转为 JPG/PNG 后再上传`);
    } else {
      setLocalError('');
    }
    const knownNos = new Set<string>(studentIndex.keys());
    setPending((prev) => {
      const next = [...prev];
      for (const f of validFiles) {
        const autoNo = matchStudentNoFromFilename(f.name, knownNos);
        next.push({
          key: `${f.name}-${f.size}-${f.lastModified}-${++pendingSeqRef.current}`,
          file: f,
          studentNo: autoNo,
          studentName: autoNo ? studentIndex.get(autoNo) || '' : '',
          matched: Boolean(autoNo),
        });
      }
      return next;
    });
  };

  const movePendingItemByKey = (itemKey: string, delta: -1 | 1) => {
    setPending((prev) => {
      const index = prev.findIndex((x) => x.key === itemKey);
      if (index < 0) return prev;
      const target = index + delta;
      if (target < 0 || target >= prev.length) return prev;
      const copy = [...prev];
      const [item] = copy.splice(index, 1);
      copy.splice(target, 0, item);
      return copy;
    });
  };

  const executeBatchUpload = async (mode: 'replace' | 'append') => {
    const payload = batchGroups.map((g) => ({
      ...g,
      mode: submittedNoSet.has(g.student_no.trim().toLowerCase()) ? mode : 'replace',
    }));
    const res = await onBatchUploadHomework(payload, effectiveAutoGrade);
    if (res.ok) {
      setPending([]);
    } else if (res.failedStudentNos.length > 0) {
      const failedSet = new Set(res.failedStudentNos);
      setPending((prev) => prev.filter((p) => !p.studentNo || failedSet.has(p.studentNo)));
    }
  };

  const openRosterModal = () => {
    rosterImportSeqRef.current += 1;
    setRosterImporting(false);
    setRosterDraft(formatRosterText(detail.roster_json));
    setRosterDefaultGrade('');
    setRosterDefaultClass('');
    setRosterError('');
    setRosterModalOpen(true);
  };

  // Excel / CSV 导入：解析为草案并与现有名单合并（同学号以导入内容覆盖，缺省年级/班级自动套用顶部默认值）。
  const handleRosterFile = async (file: File) => {
    const seq = ++rosterImportSeqRef.current;
    setRosterImporting(true);
    setRosterError('');
    try {
      const imported = await onImportRosterFile(file);
      if (!mountedRef.current || seq !== rosterImportSeqRef.current) return;
      const defGrade = rosterDefaultGradeRef.current.trim();
      const defClass = rosterDefaultClassRef.current.trim();
      setRosterDraft((prevDraft) => {
        const map = new Map<string, RosterEntry>();
        for (const r of parseRosterText(prevDraft)) map.set(r.student_no.trim().toLowerCase(), r);
        for (const r of imported) {
          const merged: RosterEntry = {
            ...r,
            grade: (r.grade ?? '').trim() || defGrade || undefined,
            class_name: (r.class_name ?? '').trim() || defClass || undefined,
          };
          map.set(r.student_no.trim().toLowerCase(), merged);
        }
        return formatRosterText([...map.values()]);
      });
    } catch (err) {
      if (mountedRef.current && seq === rosterImportSeqRef.current) {
        setRosterError((err as Error).message || '名单文件解析失败');
      }
    } finally {
      if (mountedRef.current && seq === rosterImportSeqRef.current) {
        setRosterImporting(false);
      }
    }
  };

  const draggerBody = (onFiles: (files: File[]) => void, tip: string) => (
    <Upload.Dragger
      multiple
      accept="image/*"
      disabled={busy}
      showUploadList={false}
      beforeUpload={(file, fileList) => {
        const list = fileList ?? [];
        if (file !== list[list.length - 1]) return false;
        const heicOnly = list.every((f) => HEIC_EXT_RE.test(f.name));
        if (heicOnly) {
          setLocalError('暂不支持 iPhone HEIC/HEIF 格式，请先转为 JPG / PNG 后上传');
          return false;
        }
        // 保留混合批次中的 HEIC 文件交由下游 handleFiles / addPendingFiles 统一给出跳过/拦截提示，避免静默丢页
        const all = list.filter(
          (f) => HEIC_EXT_RE.test(f.name) || f.type.startsWith('image/') || IMAGE_EXT_RE.test(f.name),
        );
        if (all.length === 0) {
          setLocalError('未检测到支持的图片文件，请拖入 JPG / PNG / WebP 等格式图片');
          return false;
        }
        onFiles(all as File[]);
        return false;
      }}
      className="!rounded-xl"
    >
      <p className="ant-upload-drag-icon">
        <InboxOutlined className="text-indigo-500" />
      </p>
      <p className="text-base font-semibold text-slate-900">{tip}</p>
      <p className="mt-1 text-sm text-slate-600">支持 JPG / PNG / WebP，上传前自动压缩</p>
    </Upload.Dragger>
  );

  return (
    <div className="space-y-6">
      {/* 上传卡片：按学生上传 / 批量上传 */}
      <Card styles={{ body: { padding: 24 } }}>
        <div className="mb-4 flex flex-wrap items-center justify-between gap-3">
          <GlassTabs<UploadMode>
            aria-label="上传模式"
            size="md"
            value={uploadMode}
            onValueChange={setUploadMode}
            options={[
              { label: '按学生上传', value: 'single' },
              { label: '批量上传', value: 'batch' },
            ]}
          />
          <span className="text-xs text-slate-600">
            {uploadMode === 'single'
              ? '选定学生后拖入其答卷（可多页），上传即排队初评'
              : '整班照片一次拖入，按名单绑定学生后排队上传 + 一键判分'}
          </span>
        </div>

        {uploadMode === 'single' ? (
          <>
            {draggerBody((files) => void handleFiles(files), '拖拽或选择学生答卷图片')}

            <div className="mt-5 flex flex-wrap items-center justify-center gap-3">
              <Select
                showSearch
                allowClear
                aria-label="搜索或选择学生"
                placeholder="搜索或选择学生（名单 / 已提交）"
                options={studentOptions}
                value={studentNo && studentIndex.has(studentNo) ? studentNo : undefined}
                onChange={(v?: string) => {
                  if (v) {
                    setStudentNo(v);
                    setStudentName(studentIndex.get(v) || '');
                    setLocalError('');
                  } else {
                    setStudentNo('');
                    setStudentName('');
                  }
                }}
                filterOption={filterStudentOption}
                disabled={busy}
                style={{ width: 280 }}
              />
              <Input
                value={studentNo}
                onChange={(e) => setStudentNo(e.target.value)}
                placeholder="学号"
                aria-label="学号"
                disabled={busy}
                className="w-36"
              />
              <Input
                value={studentName}
                onChange={(e) => setStudentName(e.target.value)}
                placeholder="姓名"
                aria-label="姓名"
                disabled={busy}
                className="w-36"
              />
              <Upload
                multiple
                accept="image/*"
                showUploadList={false}
                disabled={busy}
                beforeUpload={(file, fileList) => {
                  if (file === fileList[fileList.length - 1]) {
                    void handleFiles(fileList as File[]);
                  }
                  return false;
                }}
              >
                <GlassButton
                  material="tinted"
                  size="md"
                  className="bg-[#3291ff] text-white"
                  disabled={busy}
                >
                  {busy ? '处理中…' : '选择答卷图片上传'}
                </GlassButton>
              </Upload>
            </div>
          </>
        ) : (
          <>
            {draggerBody(addPendingFiles, '拖入整班答卷照片（可一次多张）')}
            <p className="mt-2 text-center text-xs text-slate-600">
              照片先进入下方待上传队列；文件名含学号（如 202601.jpg）时自动匹配名单学生，其余手动搜索绑定。
            </p>

            {pending.length > 0 && (
              <div className="mt-4 rounded-xl border border-slate-200">
                <div className="flex flex-wrap items-center justify-between gap-2 border-b border-slate-200 px-4 py-2.5">
                  <span className="text-sm font-semibold text-slate-800">
                    待上传队列（{pending.length} 张 · {batchGroups.length} 名学生）
                  </span>
                  <div className="flex items-center gap-2">
                    {unboundCount > 0 && (
                      <Tag color="orange">{unboundCount} 张待绑定学生</Tag>
                    )}
                    <Button size="small" disabled={busy} onClick={() => setPending([])}>
                      清空
                    </Button>
                    <Button
                      size="small"
                      type="primary"
                      disabled={busy || unboundCount > 0}
                      loading={busy}
                      onClick={() => {
                        const existing = batchGroups.filter((g) => submittedNoSet.has(g.student_no.trim().toLowerCase()));
                        if (existing.length > 0) {
                          setConflictModal({
                            kind: 'batch',
                            studentLabels: existing.map((g) => `${g.student_name} (${g.student_no})`),
                            onChoose: (mode) => {
                              setConflictModal(null);
                              void executeBatchUpload(mode);
                            },
                          });
                          return;
                        }
                        void executeBatchUpload('replace');
                      }}
                    >
                      确认批量上传（{batchGroups.length} 名学生 · {pending.length} 张）
                    </Button>
                  </div>
                </div>
                <Table
                  rowKey="key"
                  size="small"
                  pagination={pending.length > 8 ? { pageSize: 8, size: 'small' } : false}
                  columns={[
                    {
                      title: '文件',
                      key: 'name',
                      render: (_v, p) => (
                        <span className="font-mono text-xs" title={p.file.name}>
                          {p.file.name}
                        </span>
                      ),
                    },
                    {
                      title: '大小',
                      key: 'size',
                      render: (_v, p) => `${Math.max(1, Math.round(p.file.size / 1024))} KB`,
                    },
                    {
                      title: '绑定学生',
                      key: 'student',
                      render: (_v, p) => (
                        <Select
                          showSearch
                          size="small"
                          aria-label={`绑定学生 ${p.file.name}`}
                          placeholder="搜索绑定学生"
                          options={studentOptions}
                          value={p.studentNo || undefined}
                          onChange={(v?: string) =>
                            setPending((prev) =>
                              prev.map((x) =>
                                x.key === p.key
                                  ? {
                                      ...x,
                                      studentNo: v ?? '',
                                      studentName: v ? studentIndex.get(v) || '' : '',
                                      matched: false,
                                    }
                                  : x,
                              ),
                            )
                          }
                          filterOption={filterStudentOption}
                          disabled={busy}
                          style={{ minWidth: 190 }}
                        />
                      ),
                    },
                    {
                      title: '状态',
                      key: 'status',
                      render: (_v, p) =>
                        p.matched ? (
                          <Tag color="green">自动匹配</Tag>
                        ) : p.studentNo ? (
                          <Tag color="blue">已绑定</Tag>
                        ) : (
                          <Tag color="orange">待绑定</Tag>
                        ),
                    },
                    {
                      title: '页序 / 操作',
                      key: 'rm',
                      align: 'right',
                      render: (_v, p) => {
                        const realIdx = pending.findIndex((x) => x.key === p.key);
                        return (
                        <div className="flex items-center justify-end gap-1">
                          <Button
                            size="small"
                            type="text"
                            disabled={busy || realIdx <= 0}
                            aria-label={`上移 ${p.file.name}`}
                            onClick={() => movePendingItemByKey(p.key, -1)}
                          >
                            ↑
                          </Button>
                          <Button
                            size="small"
                            type="text"
                            disabled={busy || realIdx < 0 || realIdx === pending.length - 1}
                            aria-label={`下移 ${p.file.name}`}
                            onClick={() => movePendingItemByKey(p.key, 1)}
                          >
                            ↓
                          </Button>
                          <Button
                            size="small"
                            type="text"
                            danger
                            disabled={busy}
                            onClick={() => setPending((prev) => prev.filter((x) => x.key !== p.key))}
                          >
                            移除
                          </Button>
                        </div>
                        );
                      },
                    },
                  ]}
                  dataSource={pending}
                />
              </div>
            )}
          </>
        )}

        <div className="mt-4 flex flex-col items-center justify-center gap-1">
          <Checkbox
            size="md"
            checked={aiAvailable && autoGrade}
            onChange={setAutoGrade}
            disabled={busy || !aiAvailable}
            label="上传后立即执行初评（批量上传为全部上传完成后一键判分）"
          />
          {!aiAvailable && (
            <span className="text-xs text-rose-600">{aiUnavailableReason}（当前仅上传答卷）</span>
          )}
        </div>

        {uploadProgress && (
          <div className="mt-4">
            <Progress
              percent={uploadProgress.percent}
              status={uploadProgress.percent >= 100 ? 'success' : 'active'}
            />
            <p className="mt-1 text-center text-xs text-slate-600">
              正在上传第 {uploadProgress.currentFile} / {uploadProgress.total} 张（{uploadProgress.percent}%）
            </p>
          </div>
        )}

        {localError && <p className="mt-3 text-center text-sm font-medium text-rose-600">{localError}</p>}
      </Card>

      {/* 学生名单与年级/班级级联筛选 + 未提交快捷填入 */}
      <Card
        variant="outlined"
        title={
          <span className="text-base font-semibold text-slate-900">
            学生名单（{detail.roster_count}）
            {filteredMissingStudents.length > 0 && (
              <span className="ml-2 text-sm font-normal text-amber-700">
                未提交 {filteredMissingStudents.length}
                {selectedGrade !== 'all' || selectedClass !== 'all'
                  ? ` / 全班 ${detail.missing_students.length}`
                  : ''}
              </span>
            )}
          </span>
        }
        extra={
          <div className="flex flex-wrap items-center gap-2">
            {gradeClassTree.hasClassification && (
              <>
                {gradeClassTree.grades.length > 0 && (
                  <Select
                    size="small"
                    aria-label="按年级筛选"
                    value={selectedGrade}
                    onChange={handleGradeFilterChange}
                    style={{ minWidth: 112 }}
                    options={[
                      { value: 'all', label: '全部年级' },
                      ...gradeClassTree.grades.map((g) => ({ value: g, label: g })),
                    ]}
                  />
                )}
                {availableClasses.length > 0 && (
                  <Select
                    size="small"
                    aria-label="按班级筛选"
                    value={selectedClass}
                    onChange={(v: string) => setSelectedClass(v)}
                    style={{ minWidth: 120 }}
                    options={[
                      { value: 'all', label: selectedGrade === 'all' ? '全部班级' : `${selectedGrade}全部班` },
                      ...availableClasses.map((c) => ({ value: c, label: c })),
                    ]}
                  />
                )}
              </>
            )}
            <Button size="small" disabled={busy} onClick={openRosterModal}>
              导入 / 更新名单
            </Button>
          </div>
        }
      >
        <div className="mb-3 text-xs text-slate-600">
          名单支持按「年级 → 同年级多班级」分类筛选，联动上方学生选择与下方已提交列表；点击缺交学生自动填入上方学号与姓名。
        </div>
        {filteredMissingStudents.length > 0 ? (
          <div className="flex flex-wrap gap-2">
            {filteredMissingStudents.map((m) => {
              const clsLabel = formatStudentClassLabel(m);
              return (
                <Button
                  key={m.student_no}
                  disabled={busy}
                  onClick={() => {
                    setStudentNo(m.student_no);
                    setStudentName(m.student_name);
                    setLocalError('');
                  }}
                >
                  {m.student_name} ({m.student_no})
                  {clsLabel ? <span className="ml-1 text-xs text-indigo-600">· {clsLabel}</span> : null}
                </Button>
              );
            })}
          </div>
        ) : (
          <div className="text-sm text-slate-600">
            {detail.roster_count > 0
              ? selectedGrade !== 'all' || selectedClass !== 'all'
                ? '当前筛选年级/班级下的学生均已提交。'
                : '名单学生均已提交。'
              : '尚未导入名单：点击右上角「导入 / 更新名单」粘贴「学号,姓名,年级,班级」。'}
          </div>
        )}
      </Card>

      {/* 名单导入弹窗 */}
      <Modal
        open={rosterModalOpen}
        title="导入学生名单（支持年级与同年级多班级）"
        okText="保存名单"
        cancelText="取消"
        confirmLoading={busy}
        okButtonProps={{ disabled: rosterImporting || busy }}
        onCancel={() => {
          rosterImportSeqRef.current += 1;
          setRosterImporting(false);
          setRosterModalOpen(false);
          setRosterError('');
        }}
        onOk={async () => {
          if (rosterImporting || busy) return;
          const defGrade = rosterDefaultGrade.trim();
          const defClass = rosterDefaultClass.trim();
          const rawParsed = parseRosterText(rosterDraft);
          if (rawParsed.length === 0) {
            setRosterError('请至少填写一行「学号,姓名」');
            return;
          }
          // 仅对本次新增行补齐默认年级/班级，不覆写原本已存在且未分类的学生；同时保留既有备注 note。
          const existingNos = new Set(detail.roster_json.map((r) => r.student_no.trim().toLowerCase()));
          const withDefaults = rawParsed.map((entry) => {
            if (existingNos.has(entry.student_no.trim().toLowerCase())) {
              return entry;
            }
            return {
              ...entry,
              grade: entry.grade || defGrade || undefined,
              class_name: entry.class_name || defClass || undefined,
            };
          });
          const parsed = preserveRosterNotes(withDefaults, detail.roster_json);
          const ok = await onSaveRoster(parsed);
          if (ok && mountedRef.current) {
            setRosterModalOpen(false);
            setRosterError('');
          }
        }}
      >
        <div className="mb-3 grid grid-cols-1 gap-2 rounded-xl border border-slate-200 bg-slate-50 p-2.5 sm:grid-cols-2">
          <div>
            <label className="mb-1 block text-xs font-medium text-slate-700">
              默认年级（选填，补齐缺省行）
            </label>
            <Input
              size="small"
              value={rosterDefaultGrade}
              onChange={(e) => setRosterDefaultGrade(e.target.value)}
              placeholder="如：2024级 / 大二"
            />
          </div>
          <div>
            <label className="mb-1 block text-xs font-medium text-slate-700">
              默认班级（选填，便于按班逐份导入）
            </label>
            <Input
              size="small"
              value={rosterDefaultClass}
              onChange={(e) => setRosterDefaultClass(e.target.value)}
              placeholder="如：计科1班 / 计科2班"
            />
          </div>
        </div>
        <div className="mb-3 flex items-center justify-between gap-2">
          <span className="text-xs font-medium text-slate-700">
            粘贴名单（每行：学号,姓名[,年级,班级]）
          </span>
          <Upload
            accept=".xlsx,.xlsm,.csv"
            showUploadList={false}
            disabled={busy || rosterImporting}
            beforeUpload={(file) => {
              void handleRosterFile(file as File);
              return false;
            }}
          >
            <Button size="small" loading={rosterImporting} disabled={busy}>
              {rosterImporting ? '解析中…' : 'Excel / CSV 导入'}
            </Button>
          </Upload>
        </div>
        <Input.TextArea
          rows={8}
          value={rosterDraft}
          onChange={(e) => setRosterDraft(e.target.value)}
          placeholder={'每行：学号,姓名,年级,班级（年级与班级选填）\n202601,张小明,2024级,计科1班\n202602,王雨桐,2024级,计科2班'}
        />
        <p className="mt-2 text-xs text-slate-600">
          Excel / CSV 自动识别「学号 / 姓名 / 年级 / 班级」表头列；按班逐份导入时可先填上方「默认年级/默认班级」，
          系统会自动为新导入学生打标并与现有名单合并（同学号覆盖去重）。
        </p>
        {rosterError && <p className="mt-1 text-sm text-rose-600">{rosterError}</p>}
      </Modal>

      {/* 上传记录 */}
      {uploadLogs.length > 0 && (
        <Card title="本次上传记录">
          <div className="space-y-2 text-sm">
            {uploadLogs.map((log) => (
              <div
                key={log.id}
                className="flex flex-wrap items-center justify-between gap-2 rounded-xl bg-slate-50 px-3.5 py-2"
              >
                <span className="font-medium text-slate-800">{log.name}</span>
                <span className="font-mono text-xs text-emerald-700">{log.info}</span>
              </div>
            ))}
          </div>
        </Card>
      )}

      {/* 已提交答卷列表 + 一键判分 */}
      <Card
        styles={{ body: { padding: 0 } }}
        title={
          <div>
            <div className="text-base font-semibold text-slate-900">已提交答卷 ({submissions.length})</div>
            <div className="mt-0.5 text-sm font-normal text-slate-600">可随时触发一键判分（批量初评）或删除错误提交</div>
          </div>
        }
        extra={
          <GlassButton
            material="tinted"
            size="md"
            className="bg-[#3291ff] text-white"
            disabled={busy || submissions.length === 0 || !aiAvailable}
            title={!aiAvailable ? aiUnavailableReason : undefined}
            onClick={() => void onTriggerGrading()}
          >
            {busy ? '判分中…' : '一键判分（批量初评）'}
          </GlassButton>
        }
      >
        {gradingProgress?.running && (
          <div className="border-b border-slate-200 px-5 py-3">
            <div className="mb-1 flex flex-wrap items-center justify-between gap-2 text-sm text-slate-700">
              <span>
                正在初评：
                <strong className="text-slate-900">
                  {gradingProgress.processed} / {gradingProgress.total || '…'}
                </strong>{' '}
                份
              </span>
              <span className="text-xs text-slate-500">
                {gradingProgress.current_student || '准备中'}
                {gradingProgress.current_question ? ` · ${gradingProgress.current_question}` : ''}
              </span>
            </div>
            <Progress
              percent={
                gradingProgress.total > 0
                  ? Math.round((gradingProgress.processed / gradingProgress.total) * 100)
                  : 0
              }
              status="active"
              showInfo={false}
            />
          </div>
        )}
        {submissions.length === 0 ? (
          <div className="px-6 py-10">
            <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="暂未收到学生答卷，请在上方上传或批量绑定学生上传。" />
          </div>
        ) : (
          <Table
            rowKey="id"
            size="middle"
            pagination={{ pageSize: 20, showSizeChanger: true, hideOnSinglePage: true }}
            columns={columns}
            dataSource={filteredSubmissions}
            scroll={{ x: 820 }}
          />
        )}
      </Card>

      <Modal
        open={Boolean(conflictModal)}
        title="检测到同学号已有答卷"
        onCancel={() => setConflictModal(null)}
        footer={
          <div className="flex flex-wrap items-center justify-end gap-2">
            <Button onClick={() => setConflictModal(null)}>取消</Button>
            <Button
              danger
              onClick={() => conflictModal?.onChoose('replace')}
            >
              覆盖重交（清空原评分）
            </Button>
            <Button
              type="primary"
              onClick={() => conflictModal?.onChoose('append')}
            >
              追加到已有答卷末尾
            </Button>
          </div>
        }
      >
        <p className="text-sm text-slate-700">
          以下学生在本任务中已有提交记录，请选择处理方式：
        </p>
        <div className="mt-2 flex flex-wrap gap-1.5">
          {(conflictModal?.studentLabels ?? []).slice(0, 10).map((lbl) => (
            <Tag key={lbl} color="orange">{lbl}</Tag>
          ))}
          {(conflictModal?.studentLabels.length ?? 0) > 10 && (
            <Tag>等共 {conflictModal?.studentLabels.length} 人</Tag>
          )}
        </div>
        <p className="mt-3 text-xs text-slate-500">
          「追加到已有答卷末尾」会保留已上传页面并把新图追加到末尾（适合多页补传）；「覆盖重交」会替换全部页面并清空历史评分与评语。
        </p>
      </Modal>
    </div>
  );
}