import type { RosterEntry } from '../api/client';

/**
 * 学生名单文本解析：支持 2~4 列：
 * - 「学号,姓名」
 * - 「学号,姓名,班级」（若第 3 列含「级/年级」且不含「班」，识别为年级）
 * - 「学号,姓名,年级,班级」
 * 支持英文逗号 / 中文逗号 / Tab 分隔，自动跳过表头行，按学号去重（后者覆盖前者）。
 * 可传入 defaults（默认年级/默认班级），为缺省列自动补齐。
 */
export function parseRosterText(
  text: string,
  defaults?: { grade?: string; class_name?: string },
): RosterEntry[] {
  const defGrade = (defaults?.grade ?? '').trim();
  const defClass = (defaults?.class_name ?? '').trim();
  const map = new Map<string, RosterEntry>();
  for (const rawLine of text.split(/\n/)) {
    const line = rawLine.trim();
    if (!line) continue;
    const cols = line.split(/[,，\t]/).map((x) => x.trim());
    const [no, name] = cols;
    if (!no) continue;
    // 跳过表头行（如 "学号,姓名,年级,班级"、"学号\t名字"、"student_no,student_name"）
    const lowerNo = no.toLowerCase();
    const lowerName = (name || '').toLowerCase();
    if (
      no.includes('学号') ||
      lowerNo === 'student_no' ||
      lowerNo === 'id' ||
      (name && (name.includes('姓名') || name.includes('名字') || lowerName === 'student_name'))
    ) {
      continue;
    }
    let grade = '';
    let className = '';
    if (cols.length >= 4) {
      grade = cols[2] || '';
      className = cols[3] || '';
    } else if (cols.length === 3) {
      const c2 = cols[2] || '';
      if ((c2.endsWith('级') || c2.includes('年级')) && !c2.includes('班')) {
        grade = c2;
      } else {
        className = c2;
      }
    }
    if (!grade && defGrade) grade = defGrade;
    if (!className && defClass) className = defClass;

    const entry: RosterEntry = { student_no: no, student_name: name || no };
    if (grade) entry.grade = grade;
    if (className) entry.class_name = className;
    map.set(lowerNo, entry);
  }
  return [...map.values()];
}

/** 合并保留既有花名册中的 note 备注，避免文本编辑/重保存时静默丢失。 */
export function preserveRosterNotes(
  entries: RosterEntry[],
  existing: ReadonlyArray<RosterEntry>,
): RosterEntry[] {
  const noteByNo = new Map<string, string>();
  for (const r of existing) {
    const key = r.student_no.trim().toLowerCase();
    const note = (r.note ?? '').trim();
    if (key && note) noteByNo.set(key, note);
  }
  if (noteByNo.size === 0) return entries;
  return entries.map((e) => {
    if (e.note && e.note.trim()) return e;
    const prev = noteByNo.get(e.student_no.trim().toLowerCase());
    return prev ? { ...e, note: prev } : e;
  });
}

/** 将学生名单格式化为多行文本（有年级或班级时输出 4 列「学号,姓名,年级,班级」，否则 2 列）。 */
export function formatRosterText(roster: ReadonlyArray<RosterEntry>): string {
  return roster
    .map((r) => {
      const g = (r.grade ?? '').trim();
      const c = (r.class_name ?? '').trim();
      if (g || c) {
        return `${r.student_no},${r.student_name},${g},${c}`;
      }
      return `${r.student_no},${r.student_name}`;
    })
    .join('\n');
}

/** 构造按归一化（trim + lowercase）学号索引的花名册映射。 */
export function buildRosterMap(roster: ReadonlyArray<RosterEntry>): Map<string, RosterEntry> {
  const map = new Map<string, RosterEntry>();
  for (const r of roster) {
    const key = r.student_no.trim().toLowerCase();
    if (key) map.set(key, r);
  }
  return map;
}

/** 格式化单名学生的「年级 · 班级」展示标签。 */
export function formatStudentClassLabel(entry?: Pick<RosterEntry, 'grade' | 'class_name'> | null): string {
  if (!entry) return '';
  const g = (entry.grade ?? '').trim();
  const c = (entry.class_name ?? '').trim();
  if (g && c) return `${g} · ${c}`;
  return g || c || '';
}

export interface GradeClassTree {
  grades: string[];
  classesByGrade: Record<string, string[]>;
  allClasses: string[];
  hasClassification: boolean;
}

/**
 * 从花名册构建「年级 -> 同年级班级列表」级联树（自然序排列，如 1班 < 2班 < 10班）。
 */
export function buildGradeClassTree(roster: ReadonlyArray<RosterEntry>): GradeClassTree {
  const gradeSet = new Set<string>();
  const allClassSet = new Set<string>();
  const byGradeMap = new Map<string, Set<string>>();

  for (const r of roster) {
    const g = (r.grade ?? '').trim();
    const c = (r.class_name ?? '').trim();
    if (g) gradeSet.add(g);
    if (c) allClassSet.add(c);
    if (g && c) {
      let set = byGradeMap.get(g);
      if (!set) {
        set = new Set<string>();
        byGradeMap.set(g, set);
      }
      set.add(c);
    }
  }

  const natSort = (a: string, b: string) => a.localeCompare(b, 'zh-CN', { numeric: true });
  const grades = [...gradeSet].sort(natSort);
  const allClasses = [...allClassSet].sort(natSort);
  const classesByGrade: Record<string, string[]> = {};
  for (const [g, set] of byGradeMap.entries()) {
    classesByGrade[g] = [...set].sort(natSort);
  }

  return {
    grades,
    classesByGrade,
    allClasses,
    hasClassification: grades.length > 0 || allClasses.length > 0,
  };
}

/**
 * 从文件名中匹配已知学号：
 * 1. 若传入可迭代学号集合，优先按学号长度降序做边界/子串匹配（支持 U20241234、CS202401 等带字母学号）；
 * 2. 回退扫描 3 位及以上数字段（跳过时间戳前缀）。
 */
export function matchStudentNoFromFilename(
  filename: string,
  knownStudentNos: { has(no: string): boolean } & Partial<Iterable<string>>,
): string {
  const stem = filename.replace(/\.[^.]+$/, '');
  const upperStem = stem.toUpperCase();

  const upperToCanonical = new Map<string, string>();
  if (typeof (knownStudentNos as Iterable<string>)[Symbol.iterator] === 'function') {
    const sorted = [...(knownStudentNos as Iterable<string>)]
      .filter((s) => s.trim().length > 0)
      .sort((a, b) => b.length - a.length);
    for (const no of sorted) {
      const upper = no.toUpperCase();
      if (!upperToCanonical.has(upper)) {
        upperToCanonical.set(upper, no);
      }
    }
    const isAlnum = (ch: string) => /^[A-Z0-9]$/.test(ch);
    for (const no of sorted) {
      const upperNo = no.toUpperCase();
      // 循环扫描全部出现位置，避免日期时间戳前缀（如 20260412_202604_张三.jpg）首处撞边界后直接跳过
      let searchFrom = 0;
      while (searchFrom <= upperStem.length - upperNo.length) {
        const idx = upperStem.indexOf(upperNo, searchFrom);
        if (idx === -1) break;
        const before = idx > 0 ? upperStem[idx - 1] : '';
        const after = idx + upperNo.length < upperStem.length ? upperStem[idx + upperNo.length] : '';
        if (!isAlnum(before) && !isAlnum(after)) {
          return no;
        }
        searchFrom = idx + 1;
      }
    }
  }

  const matches = stem.match(/[A-Za-z]*\d{3,}/g);
  if (!matches) return '';
  for (const candidate of matches) {
    const canonical = upperToCanonical.get(candidate.toUpperCase());
    if (canonical) {
      return canonical;
    }
    if (knownStudentNos.has(candidate)) {
      return candidate;
    }
    const digitsOnly = candidate.replace(/^[A-Za-z]+/, '');
    if (digitsOnly.length >= 3) {
      const digitsCanonical = upperToCanonical.get(digitsOnly.toUpperCase());
      if (digitsCanonical) {
        return digitsCanonical;
      }
      if (knownStudentNos.has(digitsOnly)) {
        return digitsOnly;
      }
    }
  }
  return '';
}
