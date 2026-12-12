import type { ScorePointStatus } from '../api/client';

export type ScoreLevel = 'high' | 'partial' | 'zero';
export type ScoreRateLevel = 'high' | 'medium' | 'low';

export interface ScoreLevelStyle {
  label: string;
  textClass: string;
  boxClass: string;
}

export interface ScoreRateTone {
  level: ScoreRateLevel;
  textClass: string;
  badgeClass: string;
}

export interface ScorePointStyle {
  icon: string;
  label: string;
  tagColor: string;
  border: string;
  markClass: string;
  pointTextClass: string;
  title: string;
}

/**
 * 分数等级样式（全部满足 WCAG AA >= 4.5:1 对比度）。
 * - high (>= 85%): 绿系 text-emerald-800 bg-emerald-50 border-emerald-300
 * - partial (0 < s < 85%): 琥珀系 text-amber-900 bg-amber-50 border-amber-300
 * - zero (<= 0): 红系 text-rose-800 bg-rose-50 border-rose-300
 */
export const SCORE_LEVEL_STYLE: Record<ScoreLevel, ScoreLevelStyle> = {
  high: {
    label: '高分',
    textClass: 'text-emerald-800',
    boxClass: 'text-emerald-800 bg-emerald-50 border-emerald-300',
  },
  partial: {
    label: '部分得分',
    textClass: 'text-amber-900',
    boxClass: 'text-amber-900 bg-amber-50 border-amber-300',
  },
  zero: {
    label: '零分',
    textClass: 'text-rose-800',
    boxClass: 'text-rose-800 bg-rose-50 border-rose-300',
  },
};

/**
 * 得分点状态视觉映射：统一用于 OCR 原文 <mark> 高亮、右侧明细 Tag、证据左边框与分值文字。
 */
export const SCORE_POINT_STYLE: Record<ScorePointStatus, ScorePointStyle> = {
  hit: {
    icon: '✓',
    label: '命中',
    tagColor: 'green',
    border: 'border-emerald-500',
    markClass: 'bg-emerald-200 text-emerald-950',
    pointTextClass: 'text-emerald-800',
    title: '命中得分点证据',
  },
  partial: {
    icon: '≈',
    label: '连带/部分',
    tagColor: 'blue',
    border: 'border-sky-500',
    markClass: 'bg-sky-200 text-sky-950',
    pointTextClass: 'text-sky-800',
    title: '连带免扣 / 部分得分依据',
  },
  manual: {
    icon: '?',
    label: '待人工',
    tagColor: 'gold',
    border: 'border-amber-500',
    markClass: 'bg-amber-200 text-amber-950',
    pointTextClass: 'text-amber-900',
    title: '待人工核对依据',
  },
  miss: {
    icon: '✗',
    label: '未命中',
    tagColor: 'red',
    border: 'border-rose-500',
    markClass: 'bg-rose-200 text-rose-950',
    pointTextClass: 'text-rose-800',
    title: '未命中 / 错误依据',
  },
};

/**
 * 按当前得分与满分比值分类得分等级。
 */
export function classifyScoreLevel(score: number, maxScore: number): ScoreLevel {
  if (!Number.isFinite(maxScore) || maxScore <= 0 || !Number.isFinite(score) || score <= 0) {
    return 'zero';
  }
  if (score >= maxScore * 0.85) {
    return 'high';
  }
  return 'partial';
}

/**
 * 学情得分率（0..100%）视觉样式（WCAG AA >= 4.5:1）。
 */
export function getScoreRateTone(ratePct: number): ScoreRateTone {
  if (!Number.isFinite(ratePct) || ratePct < 60) {
    return {
      level: 'low',
      textClass: 'text-rose-800',
      badgeClass: 'text-rose-800 bg-rose-50 border-rose-300',
    };
  }
  if (ratePct >= 85) {
    return {
      level: 'high',
      textClass: 'text-emerald-800',
      badgeClass: 'text-emerald-800 bg-emerald-50 border-emerald-300',
    };
  }
  return {
    level: 'medium',
    textClass: 'text-amber-800',
    badgeClass: 'text-amber-800 bg-amber-50 border-amber-300',
  };
}

/**
 * 忽略空白、大小写与全半角差异（NFKC 归一化）定位子串在原文本中的起止位置 [start, end)。
 * 解决 OCR 转写出现全角字符/大小写不一致/空白差异导致证据高亮丢失的问题。
 */
export function findIndexIgnoreSpaces(
  haystack: string,
  needle: string,
  fromIndex = 0,
): { start: number; end: number } | null {
  if (!needle) return null;
  const safeFrom = Math.max(0, Math.min(fromIndex, haystack.length));
  const direct = haystack.indexOf(needle, safeFrom);
  // 仅当精确命中恰好位于起始位置时短路，避免跳过更靠前的全半角/大小写/空白归一化匹配
  if (direct === safeFrom) {
    return { start: direct, end: direct + needle.length };
  }
  const needleClean = needle.normalize('NFKC').toLowerCase().replace(/\s+/g, '');
  if (!needleClean) return null;

  let hayClean = '';
  const spans: Array<{ start: number; end: number }> = [];
  for (let i = safeFrom; i < haystack.length; ) {
    const cp = haystack.codePointAt(i)!;
    const step = cp > 0xffff ? 2 : 1;
    const ch = haystack.slice(i, i + step);
    const nextIdx = i + step;
    if (!/\s/.test(ch)) {
      const norm = ch.normalize('NFKC').toLowerCase();
      for (let k = 0; k < norm.length; k += 1) {
        if (/\s/.test(norm[k])) continue;
        spans.push({ start: i, end: nextIdx });
        hayClean += norm[k];
      }
    }
    i = nextIdx;
  }

  const idx = hayClean.indexOf(needleClean);
  if (idx < 0) return null;

  const start = spans[idx].start;
  const end = spans[idx + needleClean.length - 1].end;
  return { start, end };
}

/**
 * 查找子串在原文本中全部忽略空白/大小写/全半角差异的匹配区间（上限 maxMatches 防短词噪声刷屏）。
 */
export function findAllIndexesIgnoreSpaces(
  haystack: string,
  needle: string,
  maxMatches = 8,
): Array<{ start: number; end: number }> {
  const results: Array<{ start: number; end: number }> = [];
  if (!needle) return results;
  let cursor = 0;
  while (cursor < haystack.length && results.length < maxMatches) {
    const hit = findIndexIgnoreSpaces(haystack, needle, cursor);
    if (!hit || hit.end <= cursor) break;
    results.push(hit);
    cursor = hit.end;
  }
  return results;
}
