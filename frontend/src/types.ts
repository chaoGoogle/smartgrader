export type PageId = 'overview' | 'rubric' | 'upload' | 'review' | 'analytics' | 'settings';
export type ReviewMode = 'paper' | 'diagram';

export interface UploadLogItem {
  id: number;
  name: string;
  info: string;
}

export const TIER_OPTIONS: Array<{ value: string; label: string }> = [
  { value: 'L1_TEXT', label: 'L1 · 文字简答' },
  { value: 'L1_DIAGRAM_CALC', label: 'L1 · 图框与计算' },
  { value: 'L2_BINARY_VERTICAL', label: 'L2 · 二进制竖式' },
  { value: 'L3_CIRCUIT_DRAWING', label: 'L3 · 电路与画图' },
];

export function getTierLabel(tier: string): string {
  return TIER_OPTIONS.find((t) => t.value === tier)?.label ?? tier;
}

export const PAGE_TITLES: Record<PageId, string> = {
  overview: '任务总览',
  rubric: '题目与标准',
  upload: '收图与初评',
  review: '人工复核',
  analytics: '学情与导出',
  settings: '引擎设置',
};
