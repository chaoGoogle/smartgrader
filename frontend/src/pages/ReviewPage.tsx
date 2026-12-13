import React, { useEffect, useMemo, useRef, useState } from 'react';
import { Button, Card, Empty, Input, Select, Table, Tag } from 'antd';
import type { ColumnsType } from 'antd/es/table';
import {
  AssignmentDetail,
  L2StepDiff,
  L3CheckItem,
  ScorePoint,
  ScorePointStatus,
  SubmissionDetail,
} from '../api/client';
import { EmptyState } from '../components/EmptyState';
import {
  GlassButton,
  GlassButtonGroup,
  GlassButtonGroupItem,
  GlassButtonGroupSeparator,
  GlassTabs,
} from '../components/liquid-glass';
import { Checkbox } from '../components/liquid-glass/controls/Checkbox';
import { ReviewMode } from '../types';
import {
  classifyScoreLevel,
  findAllIndexesIgnoreSpaces,
  SCORE_LEVEL_STYLE,
  SCORE_POINT_STYLE,
} from '../utils/scoreColors';
import {
  buildGradeClassTree,
  buildRosterMap,
  formatStudentClassLabel,
} from '../utils/roster';
import {
  ANALYSIS_MODE_LABELS,
  CLASSIFICATION_SOURCE_LABELS,
  getAnalysisStrategyMeta,
  getCOErrorTagLabel,
  getCOTypeMeta,
  getPipelineStageMeta,
  getVerifierCheckFieldLabel,
} from '../utils/coProfiles';

type QueueFilter = 'all' | 'pending' | 'confirmed';
type CenterView = 'image' | 'ocr';
type StepDiff = L2StepDiff;

interface ReviewPageProps {
  detail: AssignmentDetail | null;
  reviewQueue: SubmissionDetail[];
  reviewIdx: number;
  onSelectReviewIdx: (idx: number) => void;
  reviewMode: ReviewMode;
  onChangeReviewMode: (mode: ReviewMode) => void;
  scoreEdits: Record<number, number>;
  scoreDrafts: Record<number, string>;
  onScoreDraftChange: (questionId: number, maxScore: number, rawDraft: string) => void;
  onScoreDraftBlur: (questionId: number, fallbackScore: number) => void;
  checklistEdits: Record<number, L3CheckItem[]>;
  onToggleL3Check: (questionId: number, itemId: string, maxScore: number) => void;
  teacherComment: string;
  onTeacherCommentChange: (value: string) => void;
  onConfirmCurrent: () => Promise<void>;
  onRegradeGrade: (submissionId: number, gradeId: number, pageIndex: number) => Promise<boolean>;
  onRegradeAll: () => Promise<void>;
  onRegradeCurrent: () => Promise<void>;
  busy: boolean;
  aiAvailable?: boolean;
  aiUnavailableReason?: string;
  onGoOverview: () => void;
  onGoUpload: () => void;
}

type ScorePointExt = ScorePoint & { earned_points?: number };

const STATUS_PRIORITY: Record<ScorePointStatus, number> = {
  miss: 0,
  hit: 1,
  partial: 2,
  manual: 3,
};

/**
 * OCR 转写文本：得分点证据颜色加重——区分命中（绿）、连带/部分（蓝）、
 * 待人工（琥珀）、未命中/错位（红）四种状态，且按原文本真实起止索引高亮并处理区间重叠。
 */
function renderOcrWithScoreHighlight(grade: SubmissionDetail['question_grades'][number]): React.ReactNode {
  const text =
    grade.extracted_content_json?.ocr_text ||
    '未在 OCR 版面中定位到本题作答区域，已转人工确认（不自动扣分）';
  const points = (grade.verifier_diff_json?.score_points || []) as ScorePointExt[];
  const ranges: Array<{ s: number; e: number; status: ScorePointStatus; label: string }> = [];
  for (const p of points) {
    const ev = (p.evidence || '').replace(/^…+|…+$/g, '').trim();
    if (ev.length < 2) continue;
    const matches = findAllIndexesIgnoreSpaces(text, ev, 8);
    if (matches.length === 0) continue;
    const status: ScorePointStatus =
      p.status in SCORE_POINT_STYLE ? p.status : 'manual';
    for (const match of matches) {
      ranges.push({ s: match.start, e: match.end, status, label: p.label });
    }
  }
  if (ranges.length === 0) return text;
  ranges.sort(
    (a, b) =>
      a.s - b.s ||
      a.e - b.e ||
      STATUS_PRIORITY[a.status] - STATUS_PRIORITY[b.status],
  );
  const nodes: React.ReactNode[] = [];
  let cursor = 0;
  let key = 0;
  for (const r of ranges) {
    const s = Math.max(r.s, cursor);
    if (s >= r.e) continue; // 完全被前置区间覆盖则跳过，避免嵌套或重复标记
    if (s > cursor) {
      nodes.push(<React.Fragment key={key++}>{text.slice(cursor, s)}</React.Fragment>);
    }
    const style = SCORE_POINT_STYLE[r.status];
    nodes.push(
      <mark
        key={key++}
        data-status={r.status}
        title={`${style.title}：${r.label}`}
        className={`rounded px-0.5 font-semibold ${style.markClass}`}
      >
        {text.slice(s, r.e)}
      </mark>,
    );
    cursor = r.e;
  }
  if (cursor < text.length) {
    nodes.push(<React.Fragment key={key++}>{text.slice(cursor)}</React.Fragment>);
  }
  return nodes;
}

/** 得分点标签：L1 维度命中/漏掉 + 答非所问门禁，供人工核对得分是否正确。 */
function ScorePointTags({ grade }: { grade: SubmissionDetail['question_grades'][number] }) {
  const diff = grade.verifier_diff_json || {};
  const matched = (diff.matched_dimensions as string[]) || [];
  const missed = (diff.missed_dimensions as string[]) || [];
  const relevant = diff.relevance_passed;
  if (matched.length === 0 && missed.length === 0 && relevant !== false) return null;
  return (
    <div className="mt-2 flex flex-wrap gap-1">
      {matched.map((d) => (
        <Tag key={`m-${d}`} color="green">
          {d} ✓
        </Tag>
      ))}
      {missed.map((d) => (
        <Tag key={`x-${d}`} color="red">
          {d} ✗
        </Tag>
      ))}
      {relevant === false && <Tag color="volcano">答非所问 · 0 分</Tag>}
    </div>
  );
}

/**
 * 得分点明细面板：逐项展示 AI 判分依据（颜色加重 + OCR 证据摘录 + 判定说明），
 * 让人工核对每个得分的地方是否正确；不符时可直接在上方分数框改分。
 * 旧数据无 score_points 时由命中/漏掉维度兜底生成轻量明细。
 */
function ScorePointDetailPanel({ grade }: { grade: SubmissionDetail['question_grades'][number] }) {
  const diff = grade.verifier_diff_json || {};
  let points: ScorePointExt[] = (diff.score_points || []) as ScorePointExt[];
  if (points.length === 0) {
    const matched = (diff.matched_dimensions as string[]) || [];
    const missed = (diff.missed_dimensions as string[]) || [];
    points = [
      ...matched.map((m) => ({ label: m, points: 0, status: 'hit' as const })),
      ...missed.map((m) => ({ label: m, points: 0, status: 'miss' as const })),
    ];
  }
  if (points.length === 0) return null;
  const hitCount = points.filter((p) => p.status === 'hit' || p.status === 'partial').length;
  const manualCount = points.filter((p) => p.status === 'manual').length;
  const missCount = points.filter((p) => p.status === 'miss').length;
  return (
    <div className="mt-3 rounded-xl border border-slate-200 bg-white p-3">
      <div className="mb-2 flex flex-wrap items-center justify-between gap-1.5">
        <span className="text-xs font-semibold text-slate-800">得分点明细（{points.length}）</span>
        <span className="text-[11px] text-slate-600">
          命中 <strong className="text-emerald-800">{hitCount}</strong> · 待核{' '}
          <strong className="text-amber-700">{manualCount}</strong> · 未中{' '}
          <strong className="text-rose-800">{missCount}</strong> · 不符可直接改分
        </span>
      </div>
      <ul className="space-y-1.5">
        {points.map((p, i) => {
          const status: ScorePointStatus =
            p.status in SCORE_POINT_STYLE ? p.status : 'manual';
          const style = SCORE_POINT_STYLE[status];
          const maxPts = Number.isFinite(p.points) ? Math.max(0, Number(p.points)) : 0;
          const rawEarned =
            p.earned_points !== undefined && Number.isFinite(p.earned_points)
              ? p.earned_points
              : status === 'hit'
                ? maxPts
                : 0;
          const earned = Number(
            Math.min(maxPts > 0 ? maxPts : rawEarned, Math.max(0, rawEarned)).toFixed(1),
          );
          const missed = Math.max(0, Number((maxPts - earned).toFixed(1)));
          let pointsText = '';
          if (maxPts > 0) {
            if (status === 'hit') {
              pointsText = missed > 0 ? `+${earned} / -${missed}` : `+${earned}`;
            } else if (status === 'partial') {
              pointsText =
                earned > 0
                  ? missed > 0
                    ? `+${earned} / -${missed}`
                    : `+${earned}`
                  : `-${missed}`;
            } else if (status === 'miss') {
              pointsText = earned > 0 ? `+${earned} / -${missed}` : `-${maxPts}`;
            } else {
              pointsText = earned > 0 ? `+${earned} / -${missed}` : `待核 ${maxPts} 分`;
            }
          }
          return (
            <li key={i} className="rounded-lg border border-slate-200 bg-slate-50/70 px-2.5 py-1.5">
              <div className="flex items-center justify-between gap-2">
                <span className="flex min-w-0 items-center gap-1.5 text-xs font-semibold text-slate-800">
                  <Tag color={style.tagColor} className="!mr-0 !shrink-0">
                    {style.icon} {style.label}
                  </Tag>
                  <span className="truncate" title={p.label}>
                    {p.label}
                  </span>
                </span>
                {pointsText && (
                  <span className={`shrink-0 text-xs font-bold ${style.pointTextClass}`}>
                    {pointsText}
                  </span>
                )}
              </div>
              {p.evidence && (
                <div
                  className={`mt-1 border-l-2 ${style.border} pl-2 font-mono text-[11px] leading-relaxed text-slate-700`}
                >
                  OCR 证据：{p.evidence}
                </div>
              )}
              {p.note && <div className="mt-0.5 text-[11px] leading-relaxed text-slate-600">{p.note}</div>}
            </li>
          );
        })}
      </ul>
    </div>
  );
}

/**
 * 程序验算器与计组分析管线诊断卡片：展示题型分类元信息、降级提示、错因标签，
 * 以及独立错误/连带免扣/OCR未识别统计与各类计组验算器的结构化期望值。
 */
/** 格式化位容量为 Kbits / bits 友好文本。 */
function formatCapacityBits(bits?: number): string {
  if (typeof bits !== 'number' || !Number.isFinite(bits) || bits <= 0) return '';
  if (bits >= 1024) {
    const kbits = bits / 1024;
    return Number.isInteger(kbits) ? `${kbits} Kbits` : `${Number(kbits.toFixed(2))} Kbits`;
  }
  return `${bits} bits`;
}

/** 格式化页表字节容量为 MB / KB / B 友好文本。 */
function formatByteSize(bytes?: number): string {
  if (typeof bytes !== 'number' || !Number.isFinite(bytes) || bytes <= 0) return '';
  if (bytes >= 1024 * 1024) {
    const mb = bytes / (1024 * 1024);
    return Number.isInteger(mb) ? `${mb} MB` : `${Number(mb.toFixed(2))} MB`;
  }
  if (bytes >= 1024) {
    const kb = bytes / 1024;
    return Number.isInteger(kb) ? `${kb} KB` : `${Number(kb.toFixed(2))} KB`;
  }
  return `${bytes} B`;
}

function VerifierDiagnosticsCard({ grade }: { grade: SubmissionDetail['question_grades'][number] }) {
  const diff = grade.verifier_diff_json;
  const pluginId = typeof diff?.plugin_id === 'string' ? diff.plugin_id.trim() : '';
  const profileObj =
    diff?.analysis_profile && typeof diff.analysis_profile === 'object' ? diff.analysis_profile : null;
  const fallbackReason =
    typeof diff?.verifier_fallback_reason === 'string'
      ? diff.verifier_fallback_reason.trim()
      : typeof profileObj?.verifier_fallback_reason === 'string'
        ? profileObj.verifier_fallback_reason.trim()
        : '';
  const errorTags = Array.isArray(diff?.error_tags)
    ? diff.error_tags.filter((t): t is string => typeof t === 'string' && t.trim() !== '')
    : [];
  const coTypeRaw = typeof diff?.co_question_type === 'string' ? diff.co_question_type.trim() : '';

  if (!pluginId && !profileObj && !fallbackReason && errorTags.length === 0) return null;

  const meta = getAnalysisStrategyMeta(
    grade.capability_tier,
    pluginId || null,
    coTypeRaw || null,
  );
  const coTypeMeta = coTypeRaw ? getCOTypeMeta(coTypeRaw) : null;
  const indepErrors = typeof diff.total_independent_errors === 'number' ? diff.total_independent_errors : null;
  const carryExempt =
    typeof diff.total_carry_over_exemptions === 'number' ? diff.total_carry_over_exemptions : null;
  const ocrUncertain = typeof diff.total_ocr_uncertain === 'number' ? diff.total_ocr_uncertain : null;
  const checks = Array.isArray(diff.checks) ? diff.checks : [];

  // 解析三阶段批改流水线阶段徽章（优先读取后端显式输出，缺省时兼容推断）
  const rawPipelineStage =
    (typeof profileObj?.pipeline_stage === 'string' && profileObj.pipeline_stage.trim()) ||
    (typeof diff?.pipeline_stage === 'string' && diff.pipeline_stage.trim()) ||
    (fallbackReason
      ? 'stage3_llm_fallback'
      : grade.capability_tier === 'L3_CIRCUIT_DRAWING' ||
          profileObj?.mode === 'diagram_visual_check' ||
          profileObj?.mode === 'human_visual_checklist'
        ? 'l3_visual'
        : pluginId
          ? 'stage1_regex'
          : profileObj?.mode === 'specialized_llm'
            ? 'direct_llm'
            : '');
  const pipelineStageMeta = getPipelineStageMeta(rawPipelineStage);

  const classificationConfidence =
    typeof profileObj?.classification_confidence === 'number'
      ? profileObj.classification_confidence
      : typeof profileObj?.confidence === 'number'
        ? profileObj.confidence
        : null;
  const gradingConfidence =
    typeof profileObj?.grading_confidence === 'number' ? profileObj.grading_confidence : null;

  // IEEE 754 兼容新旧字段名
  const ieeeSign = diff.expected_sign_bit ?? diff.expected_sign;
  const ieeeExp = diff.expected_exponent_bits ?? diff.expected_exponent;
  const ieeeMant = diff.expected_mantissa_bits ?? diff.expected_mantissa;
  const hasIeeeFields =
    ieeeSign !== undefined ||
    ieeeExp !== undefined ||
    ieeeMant !== undefined ||
    diff.expected_hex !== undefined ||
    diff.expected_decimal !== undefined;

  // 流水线性能指标展示判断
  const hasPipelineFields =
    diff.expected_clock_cycle_ns !== undefined ||
    diff.expected_total_time_ns !== undefined ||
    diff.expected_total_cycles !== undefined ||
    diff.expected_throughput !== undefined ||
    diff.expected_speedup !== undefined ||
    diff.expected_efficiency !== undefined ||
    diff.expected_cpi !== undefined;

  // 虚存分页与指令寻址新插件指标判断
  const hasVmPagingFields =
    diff.expected_page_offset_bits !== undefined ||
    diff.expected_vpn_bits !== undefined ||
    diff.expected_ppn_bits !== undefined ||
    diff.expected_page_table_entries !== undefined ||
    diff.expected_page_table_size_bytes !== undefined ||
    diff.expected_page_table_size_label !== undefined ||
    diff.expected_physical_addr !== undefined;

  const hasIsaFields =
    diff.expected_opcode_bits !== undefined ||
    diff.expected_addr_bits !== undefined ||
    diff.expected_effective_addr !== undefined ||
    diff.expected_operand_value !== undefined ||
    diff.expected_max_instructions !== undefined;

  const cacheSetAssocCapacityLabel =
    diff.expected_total_kbits_label || formatCapacityBits(diff.expected_total_capacity_bits);

  return (
    <div className="mt-3 rounded-xl border border-indigo-200/80 bg-indigo-50/40 p-3 space-y-2">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-1.5">
          <span className="text-xs font-semibold text-indigo-950">
            {pluginId ? '程序验算诊断' : '计组分析管线'}
          </span>
          {pipelineStageMeta && (
            <Tag
              color={pipelineStageMeta.color}
              title={pipelineStageMeta.desc || undefined}
              className="!mr-0 !text-[11px]"
            >
              {pipelineStageMeta.label}
            </Tag>
          )}
          {pluginId && (
            <Tag color={meta.color} className="!mr-0 !text-[11px]">
              {typeof diff.plugin_name === 'string' && diff.plugin_name.trim()
                ? diff.plugin_name
                : meta.badge}
            </Tag>
          )}
          {coTypeMeta && (
            <Tag color={coTypeMeta.color} className="!mr-0 !text-[11px]">
              {coTypeMeta.label}
            </Tag>
          )}
        </div>
        <div className="flex flex-wrap items-center gap-1">
          {indepErrors !== null && (
            <Tag color={indepErrors > 0 ? 'error' : 'success'} className="!mr-0 !text-[11px]">
              独立错误 {indepErrors}
            </Tag>
          )}
          {carryExempt !== null && (
            <Tag color={carryExempt > 0 ? 'blue' : 'default'} className="!mr-0 !text-[11px]">
              连带免扣 {carryExempt}
            </Tag>
          )}
          {ocrUncertain !== null && (
            <Tag color={ocrUncertain > 0 ? 'gold' : 'default'} className="!mr-0 !text-[11px]">
              OCR未识别 {ocrUncertain}
            </Tag>
          )}
        </div>
      </div>

      {/* 计组分类与分析管线元信息（analysis_profile） */}
      {profileObj && (
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1 rounded-lg border border-slate-200/80 bg-white/80 px-2.5 py-1 text-[11px] text-slate-600">
          {profileObj.mode && (
            <span>
              分析模式：
              <strong className="font-medium text-slate-800">
                {ANALYSIS_MODE_LABELS[profileObj.mode] || profileObj.mode}
              </strong>
            </span>
          )}
          {profileObj.classification_source && (
            <span>
              分类来源：
              <strong className="font-medium text-slate-800">
                {CLASSIFICATION_SOURCE_LABELS[profileObj.classification_source] ||
                  profileObj.classification_source}
              </strong>
            </span>
          )}
          {classificationConfidence !== null && (
            <span>
              分类置信度：
              <strong className="font-medium text-slate-800">
                {Math.round(classificationConfidence * 100)}%
              </strong>
            </span>
          )}
          {gradingConfidence !== null && (
            <span>
              判分置信度：
              <strong className="font-medium text-slate-800">
                {Math.round(gradingConfidence * 100)}%
              </strong>
            </span>
          )}
        </div>
      )}

      {/* 验算器降级原因提示 */}
      {fallbackReason && (
        <div className="rounded-lg border border-amber-300/80 bg-amber-50/90 px-2.5 py-1.5 text-xs text-amber-900">
          验算器降级提示：{fallbackReason}
        </div>
      )}

      {/* Cache 直接映射三段式与容量诊断 */}
      {pluginId === 'cache_direct_map' && (
        <div className="flex flex-wrap items-center gap-2 rounded-lg border border-cyan-200 bg-white px-2.5 py-1.5 font-mono text-xs text-slate-800">
          <span>Tag={diff.expected_tag_bits ?? '--'}位</span>
          <span className="text-slate-400">|</span>
          <span>Index={diff.expected_index_bits ?? '--'}位</span>
          <span className="text-slate-400">|</span>
          <span>Offset={diff.expected_offset_bits ?? '--'}位</span>
          {diff.expected_tag_entry_bits !== undefined && (
            <>
              <span className="text-slate-400">·</span>
              <span>Tag项={diff.expected_tag_entry_bits}位</span>
            </>
          )}
          {diff.expected_total_kbits_label && (
            <>
              <span className="text-slate-400">·</span>
              <span className="font-semibold text-indigo-800">总容量={diff.expected_total_kbits_label}</span>
            </>
          )}
        </div>
      )}

      {/* Cache 组相联映射诊断（含总容量与标记项位宽） */}
      {pluginId === 'cache_set_assoc' && (
        <div className="flex flex-wrap items-center gap-2 rounded-lg border border-teal-200 bg-white px-2.5 py-1.5 font-mono text-xs text-slate-800">
          <span>Tag={diff.expected_tag_bits ?? '--'}位</span>
          <span className="text-slate-400">|</span>
          <span>SetIndex={diff.expected_set_index_bits ?? diff.expected_index_bits ?? '--'}位</span>
          <span className="text-slate-400">|</span>
          <span>Offset={diff.expected_offset_bits ?? '--'}位</span>
          {diff.expected_tag_entry_bits !== undefined && (
            <>
              <span className="text-slate-400">·</span>
              <span>Tag项={diff.expected_tag_entry_bits}位</span>
            </>
          )}
          {diff.expected_hits !== undefined && (
            <>
              <span className="text-slate-400">·</span>
              <span>命中次数={diff.expected_hits}</span>
            </>
          )}
          {diff.expected_hit_rate !== undefined && (
            <>
              <span className="text-slate-400">·</span>
              <span className="font-semibold text-teal-800">
                命中率={Number((Number(diff.expected_hit_rate) <= 1 ? Number(diff.expected_hit_rate) * 100 : Number(diff.expected_hit_rate)).toFixed(2))}%
              </span>
            </>
          )}
          {cacheSetAssocCapacityLabel && (
            <>
              <span className="text-slate-400">·</span>
              <span className="font-semibold text-indigo-800">总容量={cacheSetAssocCapacityLabel}</span>
            </>
          )}
        </div>
      )}

      {/* 主存字位扩展诊断（含地址线与译码器输入位数） */}
      {pluginId === 'memory_expansion' && (
        <div className="space-y-1 rounded-lg border border-orange-200 bg-white px-2.5 py-1.5 font-mono text-xs text-slate-800">
          <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
            {diff.expected_word_groups !== undefined && <span>字扩展组数={diff.expected_word_groups}</span>}
            {diff.expected_bit_chips_per_group !== undefined && (
              <span>每组位扩展片数={diff.expected_bit_chips_per_group}</span>
            )}
            {diff.expected_total_chips !== undefined && (
              <span className="font-semibold text-orange-800">总芯片数={diff.expected_total_chips}片</span>
            )}
            {diff.expected_chip_addr_lines !== undefined && (
              <span>片内地址线={diff.expected_chip_addr_lines}位</span>
            )}
            {diff.expected_total_addr_lines !== undefined && (
              <span>总地址线={diff.expected_total_addr_lines}位</span>
            )}
            {diff.expected_decoder_inputs !== undefined && (
              <span className="font-semibold text-indigo-800">
                译码器输入={diff.expected_decoder_inputs}位
              </span>
            )}
          </div>
          {Array.isArray(diff.expected_group_ranges) && diff.expected_group_ranges.length > 0 && (
            <div className="flex flex-wrap items-center gap-1.5 font-sans text-[11px] text-slate-700">
              <span className="text-slate-500">地址范围：</span>
              {diff.expected_group_ranges.map((rng, idx) => (
                <Tag key={`${rng}-${idx}`} color="orange" className="!mr-0 font-mono !text-[11px]">
                  {rng}
                </Tag>
              ))}
            </div>
          )}
        </div>
      )}

      {/* 原码一位乘诊断摘要 */}
      {pluginId === 'sign_mag_mul' &&
        (diff.expected_sign_bit !== undefined ||
          diff.expected_sign !== undefined ||
          diff.expected_product_sign_mag !== undefined ||
          diff.expected_product !== undefined) && (
          <div className="flex flex-wrap items-center gap-x-3 gap-y-1 rounded-lg border border-purple-200 bg-white px-2.5 py-1.5 font-mono text-xs text-slate-800">
            {(diff.expected_sign_bit !== undefined || diff.expected_sign !== undefined) && (
              <span>符号位 Sf={diff.expected_sign_bit ?? diff.expected_sign}</span>
            )}
            {(diff.expected_product_sign_mag || diff.expected_product) && (
              <span className="font-semibold text-purple-800">
                标准积={diff.expected_product_sign_mag || diff.expected_product}
              </span>
            )}
          </div>
        )}

      {/* Booth 补码一位乘预备值 */}
      {pluginId === 'booth_mul' && (diff.x_twos || diff.neg_x_twos || diff.y_twos || diff.expected_product_twos) && (
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1 rounded-lg border border-purple-200 bg-white px-2.5 py-1.5 font-mono text-xs text-slate-800">
          {diff.x_twos && <span>[X]补={diff.x_twos}</span>}
          {diff.neg_x_twos && <span>[-X]补={diff.neg_x_twos}</span>}
          {diff.y_twos && <span>[Y]补={diff.y_twos}</span>}
          {diff.expected_product_twos && (
            <span className="font-semibold text-purple-800">标准积={diff.expected_product_twos}</span>
          )}
        </div>
      )}

      {/* 原码加减交替除 / 恢复余数除诊断摘要 */}
      {pluginId === 'restoring_div' &&
        (diff.expected_sign_bit !== undefined ||
          diff.expected_sign !== undefined ||
          diff.expected_quotient !== undefined ||
          diff.expected_remainder !== undefined ||
          diff.overflow !== undefined) && (
          <div className="flex flex-wrap items-center gap-x-3 gap-y-1 rounded-lg border border-pink-200 bg-white px-2.5 py-1.5 font-mono text-xs text-slate-800">
            {(diff.expected_sign_bit !== undefined || diff.expected_sign !== undefined) && (
              <span>商符号位 Qf={diff.expected_sign_bit ?? diff.expected_sign}</span>
            )}
            {diff.expected_quotient && (
              <span className="font-semibold text-pink-800">标准商={diff.expected_quotient}</span>
            )}
            {diff.expected_remainder && <span>标准余数={diff.expected_remainder}</span>}
            {typeof diff.overflow === 'boolean' && (
              <span>溢出判定={diff.overflow ? '溢出' : '无溢出'}</span>
            )}
          </div>
        )}

      {/* 虚存分页（virtual_mem_paging）诊断摘要 */}
      {pluginId === 'virtual_mem_paging' && hasVmPagingFields && (
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1 rounded-lg border border-indigo-200 bg-white px-2.5 py-1.5 font-mono text-xs text-slate-800">
          {diff.expected_vpn_bits !== undefined && <span>VPN={diff.expected_vpn_bits}位</span>}
          {diff.expected_ppn_bits !== undefined && <span>PPN={diff.expected_ppn_bits}位</span>}
          {diff.expected_page_offset_bits !== undefined && (
            <span>页内偏移={diff.expected_page_offset_bits}位</span>
          )}
          {diff.expected_page_table_entries !== undefined && (
            <span>页表项数={diff.expected_page_table_entries}</span>
          )}
          {(diff.expected_page_table_size_label || diff.expected_page_table_size_bytes !== undefined) && (
            <span className="font-semibold text-indigo-800">
              页表容量=
              {diff.expected_page_table_size_label ||
                formatByteSize(diff.expected_page_table_size_bytes)}
            </span>
          )}
          {diff.expected_physical_addr && (
            <span className="font-semibold text-emerald-800">
              物理地址={diff.expected_physical_addr}
            </span>
          )}
        </div>
      )}

      {/* 指令格式与寻址方式（isa_addressing）诊断摘要 */}
      {pluginId === 'isa_addressing' && hasIsaFields && (
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1 rounded-lg border border-lime-200 bg-white px-2.5 py-1.5 font-mono text-xs text-slate-800">
          {diff.expected_opcode_bits !== undefined && <span>操作码={diff.expected_opcode_bits}位</span>}
          {diff.expected_addr_bits !== undefined && <span>地址码={diff.expected_addr_bits}位</span>}
          {diff.expected_max_instructions !== undefined && (
            <span>最大指令数={diff.expected_max_instructions}</span>
          )}
          {diff.expected_effective_addr && (
            <span className="font-semibold text-indigo-800">
              有效地址 EA={diff.expected_effective_addr}
            </span>
          )}
          {diff.expected_operand_value && (
            <span className="font-semibold text-emerald-800">
              操作数={diff.expected_operand_value}
            </span>
          )}
        </div>
      )}

      {/* IEEE 754 浮点编码标准值（优先读取新字段并兼容历史旧字段） */}
      {pluginId === 'ieee754_float' && hasIeeeFields && (
        <div className="flex flex-wrap items-center gap-x-2 gap-y-1 rounded-lg border border-blue-200 bg-white px-2.5 py-1.5 font-mono text-xs text-slate-800">
          <span>S={ieeeSign ?? '--'}</span>
          <span className="text-slate-400">|</span>
          <span>E={ieeeExp ?? '--'}</span>
          <span className="text-slate-400">|</span>
          <span className="break-all">M={ieeeMant ?? '--'}</span>
          {diff.expected_hex && (
            <>
              <span className="text-slate-400">|</span>
              <span className="font-semibold text-indigo-800">Hex={diff.expected_hex}</span>
            </>
          )}
          {diff.expected_decimal !== undefined && diff.expected_decimal !== '' && (
            <>
              <span className="text-slate-400">|</span>
              <span className="font-semibold text-emerald-800">真值={diff.expected_decimal}</span>
            </>
          )}
        </div>
      )}

      {/* 流水线性能期望指标（时钟周期/总时间/吞吐率/加速比/效率/CPI） */}
      {pluginId === 'pipeline_perf' && hasPipelineFields && (
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1 rounded-lg border border-sky-200 bg-white px-2.5 py-1.5 font-mono text-xs text-slate-800">
          {diff.expected_clock_cycle_ns !== undefined && (
            <span>时钟周期={diff.expected_clock_cycle_ns}ns</span>
          )}
          {diff.expected_total_time_ns !== undefined && (
            <span>总时间={diff.expected_total_time_ns}ns</span>
          )}
          {diff.expected_total_cycles !== undefined && <span>总周期={diff.expected_total_cycles}</span>}
          {diff.expected_throughput !== undefined && <span>吞吐率={diff.expected_throughput}</span>}
          {diff.expected_speedup !== undefined && <span>加速比={diff.expected_speedup}</span>}
          {diff.expected_efficiency !== undefined && (
            <span>
              效率={Number((Number(diff.expected_efficiency) <= 1 ? Number(diff.expected_efficiency) * 100 : Number(diff.expected_efficiency)).toFixed(2))}%
            </span>
          )}
          {diff.expected_cpi !== undefined && <span>CPI={diff.expected_cpi}</span>}
        </div>
      )}

      {/* 错因标签 error_tags */}
      {errorTags.length > 0 && (
        <div className="flex flex-wrap items-center gap-1.5">
          <span className="text-[11px] font-medium text-rose-800">错因标签：</span>
          {errorTags.map((tag, idx) => (
            <Tag key={`${tag}-${idx}`} color="volcano" className="!mr-0 !text-[11px]">
              {getCOErrorTagLabel(tag)}
            </Tag>
          ))}
        </div>
      )}

      {/* 逐项字段核查明细 checks[]（对齐后端 field_name / expected_standard / expected_carry_over / actual / earned_points / weight_points / message） */}
      {checks.length > 0 && (
        <div className="space-y-1.5">
          <div className="text-[11px] font-medium text-slate-600">逐项字段核查明细（{checks.length}）</div>
          <div className="space-y-1">
            {checks.map((ck, idx) => {
              const st = String(ck.status || '').toLowerCase();
              const statusMeta =
                st === 'exact_match' || st === 'hit' || st === 'pass'
                  ? { color: 'green', label: '准确' }
                  : st === 'carry_over_exempt' || st === 'partial'
                    ? { color: 'blue', label: '连带免扣' }
                    : st === 'ocr_uncertain' || st === 'manual'
                      ? { color: 'gold', label: 'OCR存疑' }
                      : st === 'missing'
                        ? { color: 'default', label: '缺失' }
                        : { color: 'red', label: '偏差' };
              const rawFieldKey = ck.field_name || ck.field || '';
              const label =
                getVerifierCheckFieldLabel(rawFieldKey) || ck.label || `核查项 ${idx + 1}`;
              const expectedStd =
                ck.expected_standard !== undefined && ck.expected_standard !== ''
                  ? String(ck.expected_standard)
                  : ck.expected !== undefined && ck.expected !== ''
                    ? String(ck.expected)
                    : '';
              const expectedCarry =
                ck.expected_carry_over !== undefined && ck.expected_carry_over !== ''
                  ? String(ck.expected_carry_over)
                  : '';
              const actualVal =
                ck.actual !== undefined && ck.actual !== '' ? String(ck.actual) : '';
              const diagMsg = (ck.message || ck.note || '').trim();
              const hasPoints =
                typeof ck.earned_points === 'number' || typeof ck.weight_points === 'number';
              return (
                <div
                  key={`${rawFieldKey || label}-${idx}`}
                  className="rounded-lg border border-slate-200/80 bg-white px-2.5 py-1.5 text-[11px] text-slate-700"
                >
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="flex flex-wrap items-center gap-1.5">
                      <Tag color={statusMeta.color} className="!mr-0 !text-[11px]">
                        {statusMeta.label}
                      </Tag>
                      <span className="font-semibold text-slate-800">{label}</span>
                    </div>
                    {hasPoints ? (
                      <span className="font-mono font-semibold text-indigo-700">
                        {typeof ck.earned_points === 'number' ? ck.earned_points : '--'}
                        {typeof ck.weight_points === 'number' ? ` / ${ck.weight_points} 分` : ' 分'}
                      </span>
                    ) : typeof ck.deducted === 'number' && ck.deducted > 0 ? (
                      <span className="font-mono font-semibold text-rose-700">-{ck.deducted} 分</span>
                    ) : null}
                  </div>
                  {(expectedStd || expectedCarry || actualVal) && (
                    <div className="mt-1 flex flex-wrap items-center gap-x-3 gap-y-0.5 font-mono text-[11px] text-slate-600">
                      {expectedStd && (
                        <span>
                          标准答案：<strong className="text-slate-900">{expectedStd}</strong>
                        </span>
                      )}
                      {expectedCarry && expectedCarry !== expectedStd && (
                        <span>
                          连带容错值：<strong className="text-blue-700">{expectedCarry}</strong>
                        </span>
                      )}
                      {actualVal && (
                        <span>
                          学生作答：<strong className="text-slate-900">{actualVal}</strong>
                        </span>
                      )}
                    </div>
                  )}
                  {diagMsg && (
                    <div className="mt-0.5 leading-relaxed text-slate-600">诊断说明：{diagMsg}</div>
                  )}
                </div>
              );
            })}
          </div>
        </div>
      )}
    </div>
  );
}

/** 将二进制串中的错位索引渲染为红色高亮片段。 */
function renderHighlightedBits(bits: string, mismatchIndices: number[]): React.ReactNode {
  if (!bits) return <span className="text-slate-600">--</span>;
  const badSet = new Set(mismatchIndices);
  return bits.split('').map((ch, idx) =>
    badSet.has(idx) ? (
      <span key={idx} className="rounded bg-rose-100 px-0.5 font-bold text-rose-800">
        {ch}
      </span>
    ) : (
      <span key={idx}>{ch}</span>
    ),
  );
}

const stepDiffColumnsCache = new Map<string, ColumnsType<StepDiff>>();

function getStepDiffColumns(pluginId?: string): ColumnsType<StepDiff> {
  const cacheKey = pluginId || '__default__';
  const cached = stepDiffColumnsCache.get(cacheKey);
  if (cached) return cached;
  const isBooth = pluginId === 'booth_mul';
  const isDiv = pluginId === 'restoring_div';
  const cols: ColumnsType<StepDiff> = [
    {
      title: '轮次',
      dataIndex: 'step',
      key: 'step',
      render: (v: number) => (isDiv && v === 0 ? '初算' : `第${v}轮`),
    },
    {
      title: isDiv ? '操作说明' : '操作',
      key: 'operation',
      render: (_v, st) => {
        if (isDiv) {
          return st.note || (st.step === 0 ? '|X|-|Y| 判溢出' : '移位加减');
        }
        if (isBooth && st.judge_pair) {
          return `${st.judge_pair} · ${st.operation || ''}`;
        }
        return st.operation || '--';
      },
    },
    {
      title: '学生结果',
      key: 'student',
      render: (_v, st) => {
        if (isDiv) {
          const q = st.student_q_bit || '--';
          const r = st.student_remainder ? ` 余=${st.student_remainder}` : '';
          return `商=${q}${r}`;
        }
        if (isBooth) {
          return (
            <>
              {renderHighlightedBits(st.student_p || '', st.mismatch_indices || [])}
              {st.student_q ? ` | ${st.student_q}` : ''}
            </>
          );
        }
        return (
          <>
            {renderHighlightedBits(st.student_shifted_p || '', st.mismatch_indices || [])} |{' '}
            {st.student_shifted_q || '--'}
          </>
        );
      },
    },
    {
      title: '标准值',
      key: 'expected',
      render: (_v, st) => {
        if (isDiv) {
          return `商=${st.expected_q_bit || '--'}${st.expected_remainder ? ` 余=${st.expected_remainder}` : ''}`;
        }
        if (isBooth) {
          return `${st.expected_p || '--'}${st.expected_q ? ` | ${st.expected_q}` : ''}`;
        }
        return `${st.expected_shifted_p || '--'} | ${st.expected_shifted_q || '--'}`;
      },
    },
    {
      title: '判定',
      key: 'status',
      render: (_v, st) => {
        if (st.status === 'exact_match') return <span className="font-medium text-emerald-800">准确</span>;
        if (st.status === 'carry_over_exempt') return <Tag color="blue">连带免扣</Tag>;
        if (st.status === 'ocr_uncertain') return <Tag color="gold">OCR 未识别</Tag>;
        if (st.status === 'missing') return <Tag color="default">缺失 -{st.deducted_points}</Tag>;
        return <Tag color="error">错位 -{st.deducted_points}</Tag>;
      },
    },
  ];
  stepDiffColumnsCache.set(cacheKey, cols);
  return cols;
}

export function ReviewPage({
  detail,
  reviewQueue,
  reviewIdx,
  onSelectReviewIdx,
  reviewMode,
  onChangeReviewMode,
  scoreEdits,
  scoreDrafts,
  onScoreDraftChange,
  onScoreDraftBlur,
  checklistEdits,
  onToggleL3Check,
  teacherComment,
  onTeacherCommentChange,
  onConfirmCurrent,
  onRegradeGrade,
  onRegradeAll,
  onRegradeCurrent,
  busy,
  aiAvailable = true,
  aiUnavailableReason = 'AI 服务未连通，请先在引擎设置检查连通性',
  onGoOverview,
  onGoUpload,
}: ReviewPageProps): React.ReactElement {
  const [queueFilter, setQueueFilter] = useState<QueueFilter>('all');
  const [searchQuery, setSearchQuery] = useState('');
  const [selectedGrade, setSelectedGrade] = useState<string>('all');
  const [selectedClass, setSelectedClass] = useState<string>('all');
  const [pageIdx, setPageIdx] = useState(0);
  const [zoom, setZoom] = useState(100);
  const [refDiagramZoom, setRefDiagramZoom] = useState(100);
  const [studentDiagramZoom, setStudentDiagramZoom] = useState(100);
  const [centerView, setCenterView] = useState<CenterView>('image');
  const [l3Idx, setL3Idx] = useState(0);
  // 当前正在对照的标准参考图所属题目
  const [refQuestionId, setRefQuestionId] = useState<number | null>(null);
  const scoreScrollRef = useRef<HTMLDivElement | null>(null);

  const safeIdx = reviewQueue[reviewIdx] ? reviewIdx : 0;
  const currentSub = reviewQueue[safeIdx] ?? null;
  const isPendingOcr = currentSub?.review_status === 'pending_ocr';
  const isOcrFailed = currentSub?.review_status === 'ocr_failed';
  const canConfirm =
    Boolean(currentSub) && !isPendingOcr && !isOcrFailed && (currentSub?.question_grades.length ?? 0) > 0;

  // 切换学生时重置页码、缩放和 L3 题索引
  useEffect(() => {
    setPageIdx(0);
    setZoom(100);
    setRefDiagramZoom(100);
    setStudentDiagramZoom(100);
    setL3Idx(0);
    setRefQuestionId(null);
    if (currentSub && currentSub.pages.length === 0) {
      setCenterView('ocr');
    } else {
      setCenterView('image');
    }
  }, [currentSub?.id]);

  // 查找下一份未终审答卷索引（从当前索引之后循环查找）
  const nextPendingIdx = useMemo(() => {
    if (reviewQueue.length === 0) return -1;
    for (let offset = 1; offset <= reviewQueue.length; offset++) {
      const idx = (safeIdx + offset) % reviewQueue.length;
      if (reviewQueue[idx].review_status !== 'teacher_confirmed') {
        return idx;
      }
    }
    return -1;
  }, [reviewQueue, safeIdx]);

  const l3Grades = useMemo(
    () =>
      (currentSub?.question_grades ?? []).filter((g) => g.capability_tier === 'L3_CIRCUIT_DRAWING'),
    [currentSub],
  );

  // 含有标准参考图或文字标准答案的题目：复核时均可随时切换对照
  const referenceGrades = useMemo(
    () =>
      (currentSub?.question_grades ?? []).filter((g) => {
        if (g.reference_image_url) return true;
        const std = detail?.questions.find((q) => q.id === g.question_id)?.standard_answer;
        return Boolean(std && std.trim().length > 0);
      }),
    [currentSub, detail?.questions],
  );
  const activeRefGrade =
    referenceGrades.find((g) => g.question_id === refQuestionId) ?? referenceGrades[0] ?? null;
  // 题目文字标准答案（可单独展示，或在参考图下方补充对照）
  const activeRefText = activeRefGrade
    ? (detail?.questions.find((q) => q.id === activeRefGrade.question_id)?.standard_answer ?? '')
    : '';

  // 点击某题「对照参考答案」时，右侧顶部参考图切换到该题并滚回顶部
  const openReference = (questionId: number) => {
    setRefQuestionId(questionId);
    scoreScrollRef.current?.scrollTo({ top: 0, behavior: 'smooth' });
  };

  // 如果当前任务没有 L3 题，自动回退整卷模式
  useEffect(() => {
    if (reviewMode === 'diagram' && l3Grades.length === 0) {
      onChangeReviewMode('paper');
    }
  }, [l3Grades.length, onChangeReviewMode, reviewMode]);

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
    setSelectedGrade('all');
    setSelectedClass('all');
  }, [detail?.id]);

  useEffect(() => {
    if (selectedGrade !== 'all' && !gradeClassTree.grades.includes(selectedGrade)) {
      setSelectedGrade('all');
      setSelectedClass('all');
    } else if (selectedClass !== 'all' && !availableClasses.includes(selectedClass)) {
      setSelectedClass('all');
    }
  }, [gradeClassTree.grades, availableClasses, selectedGrade, selectedClass]);

  const filteredQueue = useMemo(() => {
    const q = searchQuery.trim().toLowerCase();
    return reviewQueue
      .map((item, originalIdx) => ({ item, originalIdx }))
      .filter(({ item }) => {
        if (queueFilter === 'pending' && item.review_status === 'teacher_confirmed') {
          return false;
        }
        if (queueFilter === 'confirmed' && item.review_status !== 'teacher_confirmed') {
          return false;
        }
        const entry = rosterMap.get(item.student_no.trim().toLowerCase());
        if (selectedGrade !== 'all' || selectedClass !== 'all') {
          if (selectedGrade !== 'all' && (entry?.grade ?? '').trim() !== selectedGrade) return false;
          if (selectedClass !== 'all' && (entry?.class_name ?? '').trim() !== selectedClass) return false;
        }
        if (q) {
          const gradeStr = (entry?.grade ?? '').toLowerCase();
          const classStr = (entry?.class_name ?? '').toLowerCase();
          if (
            !item.student_no.toLowerCase().includes(q) &&
            !item.student_name.toLowerCase().includes(q) &&
            !gradeStr.includes(q) &&
            !classStr.includes(q)
          ) {
            return false;
          }
        }
        return true;
      });
  }, [queueFilter, reviewQueue, searchQuery, rosterMap, selectedGrade, selectedClass]);

  // 复核台快捷键：仅在整卷模式且非输入元素聚焦时，按 Enter 确认终审并切换下一份
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (reviewMode !== 'paper' || !canConfirm || busy) return;
      if (e.isComposing || e.keyCode === 229 || e.repeat) return;
      if (e.ctrlKey || e.metaKey || e.altKey || e.shiftKey) return;
      const el = e.target as HTMLElement | null;
      const tag = el?.tagName;
      if (
        tag === 'INPUT' ||
        tag === 'TEXTAREA' ||
        tag === 'SELECT' ||
        tag === 'BUTTON' ||
        tag === 'A' ||
        el?.isContentEditable ||
        Boolean(
          el?.closest(
            '[role="button"], [role="combobox"], [role="listbox"], [role="option"], [role="menu"], [role="menuitem"]',
          ),
        )
      ) {
        return;
      }
      if (e.key === 'Enter') {
        // 有弹窗、抽屉、下拉菜单或气泡确认打开时，不拦截 Enter 误触发终审确认
        if (
          document.querySelector(
            '.ant-modal-wrap:not([style*="display: none"]), .ant-drawer-open, .ant-popover:not(.ant-popover-hidden), .ant-select-dropdown:not(.ant-select-dropdown-hidden)',
          )
        ) {
          return;
        }
        e.preventDefault();
        void onConfirmCurrent();
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [busy, canConfirm, onConfirmCurrent, reviewMode]);

  if (!detail) {
    return (
      <div className="p-6">
        <EmptyState
          title="尚未选择作业任务"
          description="请先在任务总览中新建或选择一个作业任务，再进入人工复核。"
          actionLabel="前往任务总览"
          onAction={onGoOverview}
        />
      </div>
    );
  }

  if (!currentSub) {
    return (
      <div className="p-6">
        <EmptyState
          title="暂无可复核的答卷"
          description="当前作业还没有学生提交记录，请先前往「收图与初评」上传学生答卷。"
          actionLabel="前往收图与初评"
          onAction={onGoUpload}
        />
      </div>
    );
  }

  const activePage = currentSub.pages[pageIdx] ?? currentSub.pages[0] ?? null;
  const activeL3Grade = l3Grades[Math.min(l3Idx, Math.max(0, l3Grades.length - 1))] ?? null;
  const currentTotal = Number(
    currentSub.question_grades
      .reduce((acc, g) => acc + (scoreEdits[g.question_id] ?? g.final_score ?? 0), 0)
      .toFixed(1),
  );
  const effectiveTotalScore = (() => {
    const qSum = detail.questions.reduce((acc, q) => acc + q.max_score, 0);
    if (qSum > 0) return qSum;
    if (detail.total_score > 0) return detail.total_score;
    return currentSub.question_grades.reduce((acc, g) => acc + g.max_score, 0);
  })();
  const totalMaxScore = effectiveTotalScore;
  const totalLevel = classifyScoreLevel(currentTotal, totalMaxScore);
  const totalStyle = SCORE_LEVEL_STYLE[totalLevel];

  return (
    <div className="flex h-[calc(100vh-4rem)] flex-col overflow-hidden bg-slate-50">
      {/* 顶部紧凑工具栏 */}
      <div className="flex shrink-0 flex-wrap items-center justify-between gap-3 border-b border-slate-200 bg-white px-5 py-2.5">
        <div className="flex flex-wrap items-center gap-3">
          <span className="text-sm font-medium text-slate-700">
            终审进度：
            <strong className="text-slate-900">
              {detail.confirmed_count} / {detail.submitted_count}
            </strong>{' '}
            份
          </span>

          {nextPendingIdx >= 0 && nextPendingIdx !== safeIdx && (
            <GlassButton
              size="sm"
              disabled={busy}
              onClick={() => onSelectReviewIdx(nextPendingIdx)}
            >
              跳到下一份待复核 →
            </GlassButton>
          )}

          {currentSub.question_grades.length < detail.questions.length && (
            <span
              className="rounded-lg border border-amber-300 bg-amber-50/70 px-2 py-1 text-xs font-medium text-amber-900"
              title="题目与标准页新增或改动题目后，旧判分不会自动更新"
            >
              任务共 {detail.questions.length} 题，本份已判 {currentSub.question_grades.length} 题 —
              点「AI 复测本份」按最新题目要求补判
            </span>
          )}

          {l3Grades.length > 0 && (
            <GlassTabs<ReviewMode>
              aria-label="复核模式"
              size="sm"
              value={reviewMode}
              onValueChange={onChangeReviewMode}
              options={[
                { label: '整卷复核', value: 'paper' },
                { label: '画图题对照', value: 'diagram' },
              ]}
            />
          )}

          {reviewMode === 'diagram' && l3Grades.length > 1 && (
            <Select
              aria-label="切换画图题"
              size="small"
              value={l3Idx}
              onChange={(v: number) => setL3Idx(v)}
              style={{ minWidth: 220 }}
              options={l3Grades.map((g, i) => ({
                value: i,
                label: `${g.question_no} · ${g.question_title}`,
              }))}
            />
          )}
        </div>

        {reviewMode === 'paper' && (
          <span className="text-xs text-slate-600">快捷键：Enter 确认终审并切换下一份</span>
        )}
      </div>

      {/* 主体工作区：独立滚动 */}
      {reviewMode === 'paper' ? (
        <div className="grid min-h-0 flex-1 grid-cols-[240px_1fr_440px] gap-4 overflow-hidden p-4 xl:grid-cols-[250px_1fr_480px]">
          {/* 左栏：学生队列 */}
          <Card
            styles={{ body: { padding: 0, display: 'flex', flexDirection: 'column', minHeight: 0 } }}
            className="!flex !min-h-0 !flex-col overflow-hidden"
          >
            <div className="shrink-0 border-b border-slate-200 p-3">
              <div className="mb-2 text-sm font-semibold text-slate-800">
                复核队列 ({filteredQueue.length})
              </div>
              <GlassButton
                size="sm"
                className="mb-2.5 w-full"
                disabled={!detail || busy || !aiAvailable}
                onClick={() => void onRegradeAll()}
                title={
                  !aiAvailable
                    ? aiUnavailableReason
                    : '按最新题目要求（标准答案 / 采分清单 / 自定义提示词）重判未终审提交（默认保护已人工终审成绩，复用 OCR 缓存）'
                }
              >
                一键 AI 复测（全班）
              </GlassButton>
              <GlassTabs<QueueFilter>
                aria-label="复核队列筛选"
                size="sm"
                className="w-full justify-between"
                value={queueFilter}
                onValueChange={setQueueFilter}
                options={[
                  { label: '全部', value: 'all' },
                  { label: '待复核', value: 'pending' },
                  { label: '已确认', value: 'confirmed' },
                ]}
              />
              <Input
                size="small"
                allowClear
                className="mt-2"
                placeholder="搜索学号 / 姓名"
                aria-label="搜索学生"
                value={searchQuery}
                onChange={(e) => setSearchQuery(e.target.value)}
              />
              {gradeClassTree.hasClassification && (
                <div className="mt-2 grid grid-cols-2 gap-1.5">
                  {gradeClassTree.grades.length > 0 && (
                    <Select
                      size="small"
                      aria-label="复核按年级筛选"
                      value={selectedGrade}
                      onChange={(nextGrade: string) => {
                        setSelectedGrade(nextGrade);
                        if (nextGrade === 'all') {
                          setSelectedClass('all');
                        } else {
                          const allowed = gradeClassTree.classesByGrade[nextGrade] ?? [];
                          if (selectedClass !== 'all' && !allowed.includes(selectedClass)) {
                            setSelectedClass('all');
                          }
                        }
                      }}
                      options={[
                        { value: 'all', label: '全部年级' },
                        ...gradeClassTree.grades.map((g) => ({ value: g, label: g })),
                      ]}
                    />
                  )}
                  {availableClasses.length > 0 && (
                    <Select
                      size="small"
                      aria-label="复核按班级筛选"
                      value={selectedClass}
                      onChange={(v: string) => setSelectedClass(v)}
                      options={[
                        { value: 'all', label: '全部班级' },
                        ...availableClasses.map((c) => ({ value: c, label: c })),
                      ]}
                    />
                  )}
                </div>
              )}
            </div>

            <div className="flex-1 space-y-2 overflow-y-auto p-3">
              {filteredQueue.length === 0 ? (
                <div className="py-8 text-center text-sm text-slate-600">暂无匹配学生</div>
              ) : (
                filteredQueue.map(({ item: s, originalIdx }) => {
                  const selected = originalIdx === safeIdx;
                  const confirmed = s.review_status === 'teacher_confirmed';
                  const pendingOcr = s.review_status === 'pending_ocr';
                  const ocrFailed = s.review_status === 'ocr_failed';
                  const ungraded = pendingOcr || ocrFailed;
                  const displayScore = confirmed ? (s.final_total ?? s.ai_draft_total) : s.ai_draft_total;
                  const queueMaxScore =
                    effectiveTotalScore > 0
                      ? effectiveTotalScore
                      : s.question_grades.reduce((acc, g) => acc + g.max_score, 0);
                  const queueLevel = classifyScoreLevel(displayScore, queueMaxScore);
                  const queueScoreStyle = SCORE_LEVEL_STYLE[queueLevel];
                  return (
                    <Button
                      key={s.id}
                      block
                      type="text"
                      disabled={busy}
                      onClick={() => onSelectReviewIdx(originalIdx)}
                      className={`!h-auto !justify-start !rounded-xl !border !p-3 !text-left ${
                        selected
                          ? '!border-indigo-600 !bg-indigo-50/70'
                          : '!border-slate-200 !bg-white hover:!bg-slate-50'
                      }`}
                    >
                      <div className="w-full">
                        <div className="flex items-center justify-between gap-2 text-sm font-semibold text-slate-900">
                          <span className="truncate">{s.student_name}</span>
                          {ungraded ? (
                            <span className="shrink-0 rounded-md border border-slate-200 bg-slate-50 px-1.5 py-0.5 text-xs font-medium text-slate-500">
                              --
                            </span>
                          ) : (
                            <span
                              data-score-level={queueLevel}
                              className={`shrink-0 rounded-md border px-1.5 py-0.5 text-xs font-semibold ${queueScoreStyle.boxClass}`}
                            >
                              {displayScore} 分
                            </span>
                          )}
                        </div>
                        <div className="mt-1 flex items-center justify-between gap-2 text-xs text-slate-600">
                          <span className="truncate">
                            {s.student_no}
                            {(() => {
                              const cls = formatStudentClassLabel(rosterMap.get(s.student_no.trim().toLowerCase()));
                              return cls ? ` · ${cls}` : '';
                            })()}
                          </span>
                          {confirmed ? (
                            <Tag color="success" className="!mr-0">已确认</Tag>
                          ) : ocrFailed ? (
                            <Tag color="error" className="!mr-0">OCR 失败</Tag>
                          ) : pendingOcr ? (
                            <Tag color="default" className="!mr-0">待初评</Tag>
                          ) : (
                            <Tag color="warning" className="!mr-0">待复核</Tag>
                          )}
                        </div>
                      </div>
                    </Button>
                  );
                })
              )}
            </div>
          </Card>

          {/* 中栏：学生答卷原图 / OCR 视图 */}
          <Card
            styles={{ body: { padding: 0, display: 'flex', flexDirection: 'column', minHeight: 0 } }}
            className="!flex !min-h-0 !flex-col overflow-hidden"
          >
            <div className="flex shrink-0 flex-wrap items-center justify-between gap-2 border-b border-slate-200 px-4 py-3">
              <h2 className="text-base font-semibold text-slate-900">
                {currentSub.student_name} ({currentSub.student_no})
              </h2>

              <div className="flex flex-wrap items-center gap-2">
                {currentSub.pages.length > 1 && centerView === 'image' && (
                  <div className="flex items-center gap-1">
                    {currentSub.pages.map((p, idx) => (
                      <Button
                        key={p.asset_id}
                        size="small"
                        type={idx === pageIdx ? 'primary' : 'default'}
                        onClick={() => setPageIdx(idx)}
                      >
                        第 {idx + 1} 页
                      </Button>
                    ))}
                  </div>
                )}

                {centerView === 'image' && activePage && (
                  <GlassButtonGroup aria-label="答卷缩放控制" size="sm">
                    <GlassButtonGroupItem aria-label="缩小" onClick={() => setZoom((z) => Math.max(50, z - 25))}>
                      -
                    </GlassButtonGroupItem>
                    <GlassButtonGroupItem onClick={() => setZoom(100)}>
                      {zoom}%
                    </GlassButtonGroupItem>
                    <GlassButtonGroupItem aria-label="放大" onClick={() => setZoom((z) => Math.min(250, z + 25))}>
                      +
                    </GlassButtonGroupItem>
                    <GlassButtonGroupSeparator />
                    <GlassButtonGroupItem
                      onClick={() =>
                        window.open(activePage.archive_url || activePage.preview_url, '_blank', 'noopener,noreferrer')
                      }
                    >
                      原图
                    </GlassButtonGroupItem>
                  </GlassButtonGroup>
                )}

                <GlassTabs<CenterView>
                  aria-label="答卷视图"
                  size="sm"
                  value={centerView}
                  onValueChange={setCenterView}
                  options={[
                    { label: '答卷图', value: 'image' },
                    { label: 'OCR 原文', value: 'ocr' },
                  ]}
                />
              </div>
            </div>

            <div className="flex-1 overflow-auto bg-slate-100/70 p-4">
              {centerView === 'image' ? (
                activePage?.preview_url ? (
                  <div className="flex justify-center">
                    <img
                      src={activePage.preview_url}
                      alt={`${currentSub.student_name} 答卷第 ${pageIdx + 1} 页`}
                      style={{ width: `${zoom}%` }}
                      className="max-w-none rounded-xl border border-slate-200 bg-white shadow-sm"
                    />
                  </div>
                ) : (
                  <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="当前答卷暂无页面图片" />
                )
              ) : (
                <div className="space-y-3">
                  <div className="flex flex-wrap items-center gap-x-3 gap-y-1 rounded-xl border border-slate-200 bg-white px-3 py-2 text-[11px] text-slate-600">
                    <span className="font-semibold text-slate-800">颜色图例</span>
                    <span>
                      <mark className={`rounded px-1 font-semibold ${SCORE_POINT_STYLE.hit.markClass}`}>
                        绿色
                      </mark>{' '}
                      命中得分点证据
                    </span>
                    <span>
                      <mark className={`rounded px-1 font-semibold ${SCORE_POINT_STYLE.partial.markClass}`}>
                        蓝色
                      </mark>{' '}
                      连带免扣 / 部分得分
                    </span>
                    <span>
                      <mark className={`rounded px-1 font-semibold ${SCORE_POINT_STYLE.manual.markClass}`}>
                        琥珀
                      </mark>{' '}
                      待人工核对
                    </span>
                    <span>
                      <mark className={`rounded px-1 font-semibold ${SCORE_POINT_STYLE.miss.markClass}`}>
                        红色
                      </mark>{' '}
                      未命中 / 错误依据
                    </span>
                    <span>右侧「得分点明细」可逐项核对</span>
                  </div>
                  {currentSub.question_grades.map((g) => (
                    <Card key={g.id} styles={{ body: { padding: 16 } }}>
                      <div className="mb-2 flex items-center justify-between gap-2">
                        <span className="text-sm font-semibold text-slate-900">
                          {g.question_no} · {g.question_title}
                        </span>
                        {currentSub.pages.length > 1 && (
                          <Select
                            size="small"
                            style={{ minWidth: 84 }}
                            placeholder="指定页码"
                            disabled={busy || !aiAvailable || isPendingOcr || isOcrFailed}
                            value={g.question_page_index ?? undefined}
                            options={currentSub.pages.map((p, i) => ({ value: i, label: `第 ${i + 1} 页` }))}
                            onChange={(v) => void onRegradeGrade(currentSub.id, g.id, v as number)}
                          />
                        )}
                      </div>
                      <pre className="whitespace-pre-wrap font-mono text-sm leading-relaxed text-slate-700">
                        {renderOcrWithScoreHighlight(g)}
                      </pre>
                      <ScorePointTags grade={g} />
                      {(() => {
                        const std = detail?.questions.find((x) => x.id === g.question_id)?.standard_answer;
                        return std ? (
                          <div className="mt-2 rounded-lg border border-indigo-200 bg-indigo-50/60 px-3 py-2">
                            <div className="text-xs font-semibold text-indigo-700">标准答案</div>
                            <pre className="whitespace-pre-wrap font-mono text-xs leading-relaxed text-slate-700">{std}</pre>
                          </div>
                        ) : null;
                      })()}
                    </Card>
                  ))}
                </div>
              )}
            </div>
          </Card>

          {/* 右栏：逐题打分与粘性确认栏 */}
          <Card
            styles={{ body: { padding: 0, display: 'flex', flexDirection: 'column', minHeight: 0 } }}
            className="!flex !min-h-0 !flex-col overflow-hidden"
          >
            {/* 顶部固定：参考答案对照（中间始终显示学生答卷，无需切换视图） */}
            <div className="shrink-0 border-b border-slate-200 p-3">
              <div className="mb-2 flex items-center justify-between gap-2">
                <span className="text-sm font-semibold text-slate-900">参考答案</span>
                {referenceGrades.length > 1 && (
                  <Select
                    aria-label="切换参考图题目"
                    size="small"
                    style={{ minWidth: 180 }}
                    value={activeRefGrade?.question_id}
                    onChange={(v: number) => setRefQuestionId(v)}
                    options={referenceGrades.map((g) => ({
                      value: g.question_id,
                      label: `${g.question_no} · ${g.question_title}`,
                    }))}
                  />
                )}
              </div>
              {activeRefGrade ? (
                <div className="space-y-2">
                  <div className="text-xs text-slate-600">
                    {activeRefGrade.question_no} · {activeRefGrade.question_title}
                  </div>
                  {activeRefGrade.reference_image_url && (
                    <div className="flex max-h-[220px] justify-center overflow-auto rounded-xl border border-slate-200 bg-white p-2">
                      <img
                        src={activeRefGrade.reference_image_url}
                        alt={`${activeRefGrade.question_no} 标准参考答案`}
                        style={{ width: '100%', maxWidth: 440 }}
                        className="rounded-lg bg-white object-contain"
                      />
                    </div>
                  )}
                  {activeRefText.trim() && (
                    <pre className="max-h-[160px] overflow-auto whitespace-pre-wrap rounded-xl border border-indigo-200 bg-indigo-50/60 p-3 font-mono text-xs leading-relaxed text-slate-800">
                      {activeRefText}
                    </pre>
                  )}
                  {!activeRefGrade.reference_image_url && !activeRefText.trim() && (
                    <div className="rounded-xl border border-dashed border-slate-300 p-4 text-center text-xs text-slate-600">
                      本题未配置参考答案或标准参考图，可到「题目与标准」页补充。
                    </div>
                  )}
                </div>
              ) : (
                <div className="rounded-xl border border-dashed border-slate-300 p-4 text-center text-xs text-slate-600">
                  {currentSub.question_grades.length === 0
                    ? '本题尚无判分结果'
                    : '本题未配置参考答案或标准参考图，可到「题目与标准」页补充。'}
                </div>
              )}
            </div>

            <div ref={scoreScrollRef} className="flex-1 space-y-3 overflow-y-auto p-4">
              {currentSub.question_grades.map((g) => {
                const qScore = scoreEdits[g.question_id] ?? g.final_score;
                const qLevel = classifyScoreLevel(qScore, g.max_score);
                const qStyle = SCORE_LEVEL_STYLE[qLevel];
                const hasRef = Boolean(
                  g.reference_image_url ||
                    detail?.questions.find((q) => q.id === g.question_id)?.standard_answer?.trim(),
                );
                return (
                <div
                  key={g.id}
                  className={`rounded-2xl border p-4 ${
                    g.needs_attention ? 'border-amber-300 bg-amber-50/40' : 'border-slate-200 bg-slate-50/60'
                  }`}
                >
                  <div className="flex items-start justify-between gap-3">
                    <div className="min-w-0">
                      <div className="flex flex-wrap items-center gap-1.5 text-sm font-semibold text-slate-900">
                        <span>
                          {g.question_no} · {g.question_title}
                        </span>
                        {(() => {
                          const meta = getAnalysisStrategyMeta(
                            g.capability_tier,
                            typeof g.verifier_diff_json?.plugin_id === 'string'
                              ? g.verifier_diff_json.plugin_id
                              : detail?.questions.find((q) => q.id === g.question_id)?.verifier_plugin ?? null,
                            typeof g.verifier_diff_json?.co_question_type === 'string'
                              ? g.verifier_diff_json.co_question_type
                              : null,
                          );
                          return (
                            <Tag color={meta.color} className="!mr-0 !text-[11px] !leading-4" title={meta.strategyLabel}>
                              {meta.badge}
                            </Tag>
                          );
                        })()}
                      </div>
                      {g.needs_attention && g.attention_reason && (
                        <div className="mt-0.5 text-xs font-medium text-amber-900">
                          {g.attention_reason}
                        </div>
                      )}
                    </div>
                    <div
                      data-score-level={qLevel}
                      className={`flex shrink-0 items-center gap-1.5 rounded-xl border px-2 py-1 text-sm font-semibold ${qStyle.boxClass}`}
                    >
                      <Input
                        type="number"
                        min={0}
                        max={g.max_score}
                        step="0.5"
                        aria-label={`${g.question_no}得分`}
                        value={scoreDrafts[g.question_id] ?? String(qScore)}
                        onChange={(e) =>
                          onScoreDraftChange(g.question_id, g.max_score, e.target.value)
                        }
                        onBlur={() => onScoreDraftBlur(g.question_id, qScore)}
                        className={`!w-20 text-center font-semibold ${qStyle.textClass}`}
                      />
                      <span className={qStyle.textClass}>/ {g.max_score}</span>
                    </div>
                  </div>

                  {g.feedback && <p className="mt-2 text-sm leading-relaxed text-slate-700">{g.feedback}</p>}

                  {/* 得分点明细：颜色加重展示得分的地方，供人工核对得分是否正确 */}
                  <ScorePointDetailPanel grade={g} />

                  {(hasRef || g.capability_tier === 'L3_CIRCUIT_DRAWING') && (
                    <div className="mt-2.5 flex flex-wrap items-center gap-2">
                      {hasRef && (
                        <Button
                          size="small"
                          onClick={() => openReference(g.question_id)}
                        >
                          对照参考答案
                        </Button>
                      )}
                      {g.capability_tier === 'L3_CIRCUIT_DRAWING' && (
                        <Button
                          size="small"
                          type="primary"
                          ghost
                          onClick={() => {
                            const found = l3Grades.findIndex((item) => item.question_id === g.question_id);
                            if (found >= 0) setL3Idx(found);
                            onChangeReviewMode('diagram');
                          }}
                        >
                          打开双图对照与清单
                        </Button>
                      )}
                    </div>
                  )}

                  {/* 程序验算器结构化诊断卡片 */}
                  <VerifierDiagnosticsCard grade={g} />

                  {/* L2 竖式逐位验算表（可横向滚动） */}
                  {g.verifier_diff_json?.step_diffs && g.verifier_diff_json.step_diffs.length > 0 && (
                    <div className="mt-3 overflow-x-auto rounded-xl border border-amber-200 bg-white">
                      <Table
                        rowKey="step"
                        size="small"
                        pagination={false}
                        columns={getStepDiffColumns(
                          typeof g.verifier_diff_json.plugin_id === 'string'
                            ? g.verifier_diff_json.plugin_id
                            : undefined,
                        )}
                        dataSource={g.verifier_diff_json.step_diffs}
                        className="min-w-[420px] font-mono text-xs"
                        rowClassName={(st) => (st.status === 'independent_error' ? 'bg-rose-50/70' : '')}
                      />
                    </div>
                  )}
                </div>
                );
              })}

              <div className="pt-1">
                <label htmlFor="teacher-comment-input" className="mb-1.5 block text-sm font-medium text-slate-700">
                  教师评语
                </label>
                <Input.TextArea
                  id="teacher-comment-input"
                  rows={2}
                  maxLength={2000}
                  value={teacherComment}
                  onChange={(e) => onTeacherCommentChange(e.target.value)}
                  placeholder="可选：填写订正建议或评分说明"
                />
              </div>
            </div>

            {/* 粘性底部确认栏 */}
            <div className="flex shrink-0 flex-col gap-1.5 border-t border-slate-200 bg-white px-4 py-3">
              {isPendingOcr && <p className="text-xs text-amber-900">请先在收图页执行批量初评后再终审</p>}
              {isOcrFailed && (
                <p className="text-xs font-medium text-rose-700">
                  OCR 识别失败（未写入假成绩），请检查本地视觉模型服务后点击下方「AI 复测本份」重试 OCR
                </p>
              )}
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="text-sm text-slate-700">
                  终审总分：
                  <strong
                    data-score-level={totalLevel}
                    className={`rounded-md border px-1.5 py-0.5 text-lg font-bold ${totalStyle.boxClass}`}
                  >
                    {currentTotal}
                  </strong>{' '}
                  / {totalMaxScore}
                </div>
                <div className="flex items-center gap-2.5">
                  <GlassButton
                    size="md"
                    disabled={busy || !aiAvailable}
                    onClick={() => void onRegradeCurrent()}
                    title={
                      !aiAvailable
                        ? aiUnavailableReason
                        : '按最新题目要求（标准答案 / 采分清单 / 自定义提示词）重新判本份全部题目'
                    }
                  >
                    AI 复测本份
                  </GlassButton>
                  <GlassButton
                    material="tinted"
                    size="md"
                    className="bg-[#047857] text-white"
                    style={{ background: canConfirm ? '#047857' : undefined }}
                    onClick={() => void onConfirmCurrent()}
                    disabled={busy || !canConfirm}
                  >
                    确认终审并切换下一份
                  </GlassButton>
                </div>
              </div>
            </div>
          </Card>
        </div>
      ) : (
        /* L3 画图题双图对照模式 */
        <div className="grid min-h-0 flex-1 grid-cols-1 gap-4 overflow-hidden p-4 lg:grid-cols-[1fr_1fr_380px]">
          <Card
            styles={{ body: { padding: 0, display: 'flex', flexDirection: 'column', minHeight: 0 } }}
            className="!flex !min-h-0 !flex-col overflow-hidden"
            title={`标准参考图${activeL3Grade ? ` · ${activeL3Grade.question_no}` : ''}`}
            extra={
              activeL3Grade?.reference_image_url ? (
                <div className="flex items-center gap-1.5">
                  <Button
                    size="small"
                    onClick={() => setRefDiagramZoom((z) => Math.max(50, z - 25))}
                    aria-label="缩小参考图"
                  >
                    -
                  </Button>
                  <Button size="small" onClick={() => setRefDiagramZoom(100)}>
                    {refDiagramZoom}%
                  </Button>
                  <Button
                    size="small"
                    onClick={() => setRefDiagramZoom((z) => Math.min(300, z + 25))}
                    aria-label="放大参考图"
                  >
                    +
                  </Button>
                  <a
                    href={activeL3Grade.reference_image_url}
                    target="_blank"
                    rel="noreferrer"
                    className="ml-1 text-xs text-indigo-600 hover:underline"
                  >
                    原图
                  </a>
                </div>
              ) : null
            }
          >
            <div className="flex-1 overflow-auto p-4">
              {activeL3Grade?.reference_image_url ? (
                <img
                  src={activeL3Grade.reference_image_url}
                  alt="标准参考图"
                  style={{ width: `${refDiagramZoom}%`, maxWidth: 'none' }}
                  className="rounded-xl border border-slate-200 object-contain"
                />
              ) : (
                <Empty
                  image={Empty.PRESENTED_IMAGE_SIMPLE}
                  description="暂未上传标准参考图，可在「题目与标准」页面上传。"
                />
              )}
            </div>
          </Card>

          <Card
            styles={{ body: { padding: 0, display: 'flex', flexDirection: 'column', minHeight: 0 } }}
            className="!flex !min-h-0 !flex-col overflow-hidden"
            title={`学生手绘图 · ${currentSub.student_name}`}
            extra={
              activeL3Grade?.cropped_diagram_url ? (
                <div className="flex items-center gap-1.5">
                  <Button
                    size="small"
                    onClick={() => setStudentDiagramZoom((z) => Math.max(50, z - 25))}
                    aria-label="缩小手绘图"
                  >
                    -
                  </Button>
                  <Button size="small" onClick={() => setStudentDiagramZoom(100)}>
                    {studentDiagramZoom}%
                  </Button>
                  <Button
                    size="small"
                    onClick={() => setStudentDiagramZoom((z) => Math.min(300, z + 25))}
                    aria-label="放大手绘图"
                  >
                    +
                  </Button>
                  <a
                    href={activeL3Grade.cropped_diagram_url}
                    target="_blank"
                    rel="noreferrer"
                    className="ml-1 text-xs text-indigo-600 hover:underline"
                  >
                    原图
                  </a>
                </div>
              ) : null
            }
          >
            <div className="flex-1 overflow-auto p-4">
              {activeL3Grade?.cropped_diagram_url ? (
                <img
                  src={activeL3Grade.cropped_diagram_url}
                  alt="学生手绘图"
                  style={{ width: `${studentDiagramZoom}%`, maxWidth: 'none' }}
                  className="rounded-xl border border-slate-200 object-contain"
                />
              ) : (
                <div className="rounded-xl border border-slate-200 bg-slate-50 p-4 font-mono text-sm text-slate-700">
                  {activeL3Grade?.extracted_content_json?.ocr_text || '暂无裁切图像'}
                </div>
              )}
            </div>
          </Card>

          <Card
            styles={{ body: { padding: 0, display: 'flex', flexDirection: 'column', minHeight: 0 } }}
            className="!flex !min-h-0 !flex-col overflow-hidden"
            title="采分核查清单"
          >
            <div className="flex-1 space-y-2.5 overflow-y-auto p-4">
              {activeL3Grade &&
                (checklistEdits[activeL3Grade.question_id] || []).map((item) => (
                  <div
                    key={item.id}
                    className={`flex items-start gap-2.5 rounded-xl border p-3 text-sm transition ${
                      item.checked
                        ? 'border-emerald-300 bg-emerald-50/60'
                        : 'border-slate-200 bg-white'
                    }`}
                  >
                    <Checkbox
                      size="sm"
                      checked={item.checked}
                      onChange={() =>
                        onToggleL3Check(activeL3Grade.question_id, item.id, activeL3Grade.max_score)
                      }
                      label=""
                    />
                    <div className="min-w-0 flex-1">
                      <div className="flex items-center justify-between gap-2 font-semibold text-slate-900">
                        <span>{item.label}</span>
                        <span className="shrink-0 text-indigo-700">+{item.points} 分</span>
                      </div>
                      <div className="mt-0.5 text-xs text-slate-600">{item.reason || item.desc}</div>
                    </div>
                  </div>
                ))}
            </div>
            {activeL3Grade && (
              <div className="flex shrink-0 items-center justify-between border-t border-slate-200 bg-white px-4 py-3">
                <span className="text-sm font-semibold text-slate-900">
                  本题得分：{scoreEdits[activeL3Grade.question_id] ?? activeL3Grade.final_score} /{' '}
                  {activeL3Grade.max_score}
                </span>
                <GlassButton
                  material="tinted"
                  size="md"
                  className="bg-[#3291ff] text-white"
                  onClick={() => onChangeReviewMode('paper')}
                >
                  返回整卷复核
                </GlassButton>
              </div>
            )}
          </Card>
        </div>
      )}
    </div>
  );
}
