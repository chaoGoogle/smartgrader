import React, { useState } from 'react';
import { AssignmentDetail, SubmissionDetail } from '../api/client';
import { EmptyState } from '../components/EmptyState';
import { UploadLogItem } from '../types';

const IMAGE_EXT_RE = /\.(jpe?g|png|webp|bmp|gif|heic)$/i;

interface UploadPageProps {
  detail: AssignmentDetail | null;
  submissions: SubmissionDetail[];
  uploadLogs: UploadLogItem[];
  busy: boolean;
  onUploadHomework: (
    studentNo: string,
    studentName: string,
    files: File[],
    autoGrade: boolean,
  ) => Promise<boolean>;
  onTriggerGrading: () => Promise<void>;
  onDeleteSubmission: (submissionId: number, studentName: string) => Promise<void>;
  onOpenReviewForStudent: (submissionId: number) => void;
  onGoOverview: () => void;
}

export function UploadPage({
  detail,
  submissions,
  uploadLogs,
  busy,
  onUploadHomework,
  onTriggerGrading,
  onDeleteSubmission,
  onOpenReviewForStudent,
  onGoOverview,
}: UploadPageProps): React.ReactElement {
  const [studentNo, setStudentNo] = useState('');
  const [studentName, setStudentName] = useState('');
  const [autoGrade, setAutoGrade] = useState(true);
  const [isDragging, setIsDragging] = useState(false);
  const [localError, setLocalError] = useState('');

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

  const handleFiles = async (files: File[]) => {
    if (files.length === 0 || busy) return;
    const cleanedNo = studentNo.trim();
    const cleanedName = studentName.trim();
    if (!cleanedNo || !cleanedName) {
      setLocalError('请先填写学号和姓名（也可点击下方缺交学生快速填入）');
      return;
    }
    setLocalError('');
    const ok = await onUploadHomework(cleanedNo, cleanedName, files, autoGrade);
    if (ok) {
      setStudentNo('');
      setStudentName('');
    }
  };

  return (
    <div className="space-y-6">
      {/* 上传卡片 */}
      <div
        onDragOver={(e) => {
          e.preventDefault();
          if (!busy) setIsDragging(true);
        }}
        onDragLeave={() => setIsDragging(false)}
        onDrop={(e) => {
          e.preventDefault();
          setIsDragging(false);
          if (busy) return;
          const allDropped = Array.from(e.dataTransfer.files);
          if (allDropped.length === 0) return;
          const dropped = allDropped.filter(
            (f) => f.type.startsWith('image/') || IMAGE_EXT_RE.test(f.name),
          );
          if (dropped.length === 0) {
            setLocalError('未检测到支持的图片文件，请拖入 JPG / PNG / WebP 等格式图片');
            return;
          }
          void handleFiles(dropped);
        }}
        className={`rounded-xl border-2 border-dashed p-6 transition ${
          isDragging
            ? 'border-indigo-500 bg-indigo-50/70'
            : 'border-slate-300 bg-white'
        }`}
      >
        <div className="text-center">
          <h2 className="text-base font-semibold text-slate-900">拖拽或选择学生答卷图片</h2>
          <p className="mt-1 text-sm text-slate-500">支持 JPG / PNG / WebP，上传前自动压缩</p>
        </div>

        <div className="mt-5 flex flex-wrap items-center justify-center gap-3">
          <input
            value={studentNo}
            onChange={(e) => setStudentNo(e.target.value)}
            placeholder="学号"
            aria-label="学号"
            disabled={busy}
            className="w-36 rounded-lg border border-slate-300 bg-white px-3 py-2 text-sm focus:border-indigo-500 focus:outline-none focus:ring-1 focus:ring-indigo-500 disabled:bg-slate-100"
          />
          <input
            value={studentName}
            onChange={(e) => setStudentName(e.target.value)}
            placeholder="姓名"
            aria-label="姓名"
            disabled={busy}
            className="w-36 rounded-lg border border-slate-300 bg-white px-3 py-2 text-sm focus:border-indigo-500 focus:outline-none focus:ring-1 focus:ring-indigo-500 disabled:bg-slate-100"
          />
          <label
            className={`rounded-lg bg-indigo-600 px-4 py-2 text-sm font-medium text-white transition ${
              busy ? 'cursor-not-allowed opacity-50' : 'cursor-pointer hover:bg-indigo-700'
            }`}
          >
            {busy ? '处理中…' : '选择答卷图片上传'}
            <input
              type="file"
              accept="image/*"
              multiple
              disabled={busy}
              className="hidden"
              onChange={(e) => {
                const picked = Array.from(e.target.files ?? []);
                e.target.value = '';
                void handleFiles(picked);
              }}
            />
          </label>
        </div>

        <div className="mt-3 flex items-center justify-center">
          <label className="flex cursor-pointer items-center gap-2 text-sm text-slate-600">
            <input
              type="checkbox"
              checked={autoGrade}
              onChange={(e) => setAutoGrade(e.target.checked)}
              disabled={busy}
              className="h-4 w-4 rounded border-slate-300 text-indigo-600 focus:ring-indigo-500"
            />
            上传后立即执行初评
          </label>
        </div>

        {localError && (
          <p className="mt-3 text-center text-sm font-medium text-rose-600">{localError}</p>
        )}
      </div>

      {/* 缺交学生快捷填入 */}
      {detail.missing_students.length > 0 && (
        <div className="rounded-xl border border-slate-200 bg-white p-5">
          <div className="mb-3 flex items-center justify-between">
            <h3 className="text-sm font-semibold text-slate-900">
              未提交学生 ({detail.missing_students.length})
            </h3>
            <span className="text-xs text-slate-500">点击学生自动填入上方学号与姓名</span>
          </div>
          <div className="flex flex-wrap gap-2">
            {detail.missing_students.map((m) => (
              <button
                key={m.student_no}
                type="button"
                disabled={busy}
                onClick={() => {
                  setStudentNo(m.student_no);
                  setStudentName(m.student_name);
                  setLocalError('');
                }}
                className="rounded-lg border border-amber-200 bg-amber-50 px-3 py-1.5 text-sm font-medium text-amber-800 hover:bg-amber-100 disabled:opacity-50"
              >
                {m.student_name} ({m.student_no})
              </button>
            ))}
          </div>
        </div>
      )}

      {/* 上传记录 */}
      {uploadLogs.length > 0 && (
        <div className="rounded-xl border border-slate-200 bg-white p-5">
          <h3 className="mb-3 text-sm font-semibold text-slate-900">本次上传记录</h3>
          <div className="space-y-2 text-sm">
            {uploadLogs.map((log) => (
              <div
                key={log.id}
                className="flex flex-wrap items-center justify-between gap-2 rounded-lg bg-slate-50 px-3.5 py-2"
              >
                <span className="font-medium text-slate-800">{log.name}</span>
                <span className="font-mono text-xs text-emerald-700">{log.info}</span>
              </div>
            ))}
          </div>
        </div>
      )}

      {/* 已提交答卷列表 + 批量初评 */}
      <div className="rounded-xl border border-slate-200 bg-white">
        <div className="flex flex-wrap items-center justify-between gap-3 border-b border-slate-200 px-5 py-4">
          <div>
            <h3 className="text-base font-semibold text-slate-900">
              已提交答卷 ({submissions.length})
            </h3>
            <p className="text-sm text-slate-500">可随时触发批量初评或删除错误提交</p>
          </div>
          <button
            type="button"
            disabled={busy || submissions.length === 0}
            onClick={() => void onTriggerGrading()}
            className="rounded-lg bg-indigo-600 px-4 py-2 text-sm font-medium text-white hover:bg-indigo-700 disabled:cursor-not-allowed disabled:opacity-50"
          >
            开始批量初评
          </button>
        </div>

        {submissions.length === 0 ? (
          <div className="px-6 py-12 text-center text-sm text-slate-500">
            暂未收到学生答卷，请在上方填写学生信息并上传图片。
          </div>
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full text-left text-sm">
              <thead>
                <tr className="border-b border-slate-200 bg-slate-50 text-slate-600">
                  <th className="px-5 py-3 font-medium">学号</th>
                  <th className="px-4 py-3 font-medium">姓名</th>
                  <th className="px-4 py-3 font-medium">页数</th>
                  <th className="px-4 py-3 font-medium">状态</th>
                  <th className="px-4 py-3 font-medium">初评 / 终审分</th>
                  <th className="px-5 py-3 text-right font-medium">操作</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-200">
                {submissions.map((s) => (
                  <tr key={s.id} className="hover:bg-slate-50/70">
                    <td className="px-5 py-3 font-mono text-slate-700">{s.student_no}</td>
                    <td className="px-4 py-3 font-medium text-slate-900">{s.student_name}</td>
                    <td className="px-4 py-3 text-slate-600">{s.pages.length} 页</td>
                    <td className="px-4 py-3">
                      {s.review_status === 'teacher_confirmed' ? (
                        <span className="rounded-full bg-emerald-100 px-2.5 py-0.5 text-xs font-medium text-emerald-700">
                          已终审
                        </span>
                      ) : s.review_status === 'ai_draft' ? (
                        <span className="rounded-full bg-amber-100 px-2.5 py-0.5 text-xs font-medium text-amber-800">
                          待复核
                        </span>
                      ) : (
                        <span className="rounded-full bg-slate-100 px-2.5 py-0.5 text-xs font-medium text-slate-600">
                          待初评
                        </span>
                      )}
                    </td>
                    <td className="px-4 py-3 text-slate-700">
                      {s.review_status === 'teacher_confirmed' && s.final_total !== null
                        ? `${s.final_total} 分`
                        : `${s.ai_draft_total} 分（初评）`}
                    </td>
                    <td className="px-5 py-3">
                      <div className="flex items-center justify-end gap-2">
                        <button
                          type="button"
                          onClick={() => onOpenReviewForStudent(s.id)}
                          className="rounded-md border border-slate-300 bg-white px-2.5 py-1 text-xs font-medium text-slate-700 hover:bg-slate-50"
                        >
                          查看复核
                        </button>
                        <button
                          type="button"
                          disabled={busy}
                          onClick={() => void onDeleteSubmission(s.id, s.student_name)}
                          className="rounded-md border border-rose-200 bg-white px-2.5 py-1 text-xs font-medium text-rose-600 hover:bg-rose-50 disabled:opacity-50"
                        >
                          删除
                        </button>
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </div>
    </div>
  );
}
