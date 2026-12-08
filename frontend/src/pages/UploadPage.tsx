import React, { useState } from 'react';
import { Button, Card, Checkbox, Empty, Input, Progress, Table, Tag, Upload } from 'antd';
import { InboxOutlined } from '@ant-design/icons';
import type { ColumnsType } from 'antd/es/table';
import { AssignmentDetail, GradeProgress, SubmissionDetail } from '../api/client';
import { EmptyState } from '../components/EmptyState';
import { UploadLogItem } from '../types';

const IMAGE_EXT_RE = /\.(jpe?g|png|webp|bmp|gif|heic)$/i;

interface UploadPageProps {
  detail: AssignmentDetail | null;
  submissions: SubmissionDetail[];
  uploadLogs: UploadLogItem[];
  uploadProgress: { current: number; total: number; percent: number } | null;
  gradingProgress: GradeProgress | null;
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
  uploadProgress,
  gradingProgress,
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

  const statusTag = (s: SubmissionDetail) => {
    if (s.review_status === 'teacher_confirmed') return <Tag color="success">已终审</Tag>;
    if (s.review_status === 'ai_draft') return <Tag color="warning">待复核</Tag>;
    return <Tag color="default">待初评</Tag>;
  };

  const columns: ColumnsType<SubmissionDetail> = [
    { title: '学号', dataIndex: 'student_no', key: 'student_no', render: (v: string) => <span className="font-mono">{v}</span> },
    { title: '姓名', dataIndex: 'student_name', key: 'student_name', render: (v: string) => <span className="font-medium text-slate-900">{v}</span> },
    { title: '页数', key: 'pages', render: (_v, s) => `${s.pages.length} 页` },
    { title: '状态', key: 'status', render: (_v, s) => statusTag(s) },
    {
      title: '初评 / 终审分',
      key: 'score',
      render: (_v, s) =>
        s.review_status === 'teacher_confirmed' && s.final_total !== null
          ? `${s.final_total} 分`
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
          <Button size="small" danger disabled={busy} onClick={() => void onDeleteSubmission(s.id, s.student_name)}>
            删除
          </Button>
        </div>
      ),
    },
  ];

  return (
    <div className="space-y-6">
      {/* 上传卡片 */}
      <Card bordered style={{ borderRadius: 14 }} bodyStyle={{ padding: 24 }}>
        <Upload.Dragger
          multiple
          accept="image/*"
          disabled={busy}
          showUploadList={false}
          beforeUpload={(file, fileList) => {
            const all = (fileList ?? []).filter(
              (f) => f.type.startsWith('image/') || IMAGE_EXT_RE.test(f.name),
            );
            if (all.length === 0) {
              setLocalError('未检测到支持的图片文件，请拖入 JPG / PNG / WebP 等格式图片');
              return false;
            }
            // 仅在批量中的最后一个文件上触发一次上传，避免重复提交
            if (file === fileList[fileList.length - 1]) {
              void handleFiles(all as File[]);
            }
            return false;
          }}
          className="!rounded-xl"
        >
          <p className="ant-upload-drag-icon">
            <InboxOutlined className="text-indigo-500" />
          </p>
          <p className="text-base font-semibold text-slate-900">拖拽或选择学生答卷图片</p>
          <p className="mt-1 text-sm text-slate-500">支持 JPG / PNG / WebP，上传前自动压缩</p>
        </Upload.Dragger>

        <div className="mt-5 flex flex-wrap items-center justify-center gap-3">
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
            <Button type="primary" loading={busy}>
              {busy ? '处理中…' : '选择答卷图片上传'}
            </Button>
          </Upload>
        </div>

        <div className="mt-3 flex items-center justify-center">
          <Checkbox checked={autoGrade} onChange={(e) => setAutoGrade(e.target.checked)} disabled={busy}>
            上传后立即执行初评
          </Checkbox>
        </div>

        {uploadProgress && (
          <div className="mt-4">
            <Progress
              percent={uploadProgress.percent}
              status={uploadProgress.percent >= 100 ? 'success' : 'active'}
            />
            <p className="mt-1 text-center text-xs text-slate-500">
              正在上传第 {uploadProgress.current} / {uploadProgress.total} 张
            </p>
          </div>
        )}

        {localError && <p className="mt-3 text-center text-sm font-medium text-rose-600">{localError}</p>}
      </Card>

      {/* 缺交学生快捷填入 */}
      {detail.missing_students.length > 0 && (
        <Card bordered style={{ borderRadius: 14 }} title={`未提交学生 (${detail.missing_students.length})`}>
          <div className="mb-3 text-xs text-slate-500">点击学生自动填入上方学号与姓名</div>
          <div className="flex flex-wrap gap-2">
            {detail.missing_students.map((m) => (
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
              </Button>
            ))}
          </div>
        </Card>
      )}

      {/* 上传记录 */}
      {uploadLogs.length > 0 && (
        <Card bordered style={{ borderRadius: 14 }} title="本次上传记录">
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

      {/* 已提交答卷列表 + 批量初评 */}
      <Card
        bordered
        style={{ borderRadius: 14 }}
        bodyStyle={{ padding: 0 }}
        title={
          <div>
            <div className="text-base font-semibold text-slate-900">已提交答卷 ({submissions.length})</div>
            <div className="mt-0.5 text-sm font-normal text-slate-500">可随时触发批量初评或删除错误提交</div>
          </div>
        }
        extra={
          <Button
            type="primary"
            disabled={busy || submissions.length === 0}
            loading={busy}
            onClick={() => void onTriggerGrading()}
          >
            开始批量初评
          </Button>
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
            <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="暂未收到学生答卷，请在上方填写学生信息并上传图片。" />
          </div>
        ) : (
          <Table
            rowKey="id"
            size="middle"
            pagination={false}
            columns={columns}
            dataSource={submissions}
            scroll={{ x: 820 }}
          />
        )}
      </Card>
    </div>
  );
}
