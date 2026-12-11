/**
 * 学生名单文本解析：每行「学号,姓名」，支持英文逗号 / 中文逗号 / Tab 分隔；
 * 自动跳过常见表头行（含「学号」「姓名」），按学号去重（后者覆盖前者），姓名缺省时以学号兜底。
 */
export function parseRosterText(
  text: string,
): Array<{ student_no: string; student_name: string }> {
  const map = new Map<string, { student_no: string; student_name: string }>();
  for (const rawLine of text.split(/\n/)) {
    const line = rawLine.trim();
    if (!line) continue;
    const [no, name] = line.split(/[,，\t]/).map((x) => x.trim());
    if (!no) continue;
    // 跳过表头行（如 "学号,姓名"、"学号\t名字"、"student_no,student_name"）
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
    map.set(no, { student_no: no, student_name: name || no });
  }
  return [...map.values()];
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

  if (typeof (knownStudentNos as Iterable<string>)[Symbol.iterator] === 'function') {
    const sorted = [...(knownStudentNos as Iterable<string>)]
      .filter((s) => s.trim().length > 0)
      .sort((a, b) => b.length - a.length);
    for (const no of sorted) {
      const upperNo = no.toUpperCase();
      const idx = upperStem.indexOf(upperNo);
      if (idx === -1) continue;
      // 避免短学号误命中长数字串中间（如 "202601" 命中 "20260199"）
      const before = idx > 0 ? upperStem[idx - 1] : '';
      const after = idx + upperNo.length < upperStem.length ? upperStem[idx + upperNo.length] : '';
      const isAlnum = (ch: string) => /^[A-Z0-9]$/.test(ch);
      if (!isAlnum(before) && !isAlnum(after)) {
        return no;
      }
    }
  }

  const matches = stem.match(/[A-Za-z]*\d{3,}/g);
  if (!matches) return '';
  for (const candidate of matches) {
    if (knownStudentNos.has(candidate)) {
      return candidate;
    }
    const digitsOnly = candidate.replace(/^[A-Za-z]+/, '');
    if (digitsOnly.length >= 3 && knownStudentNos.has(digitsOnly)) {
      return digitsOnly;
    }
  }
  return '';
}
