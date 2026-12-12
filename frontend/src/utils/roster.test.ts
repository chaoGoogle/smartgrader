import { describe, expect, it } from 'vitest';
import {
  buildGradeClassTree,
  buildRosterMap,
  formatRosterText,
  formatStudentClassLabel,
  parseRosterText,
  preserveRosterNotes,
} from './roster';

describe('roster 年级与同年级多班级分类工具', () => {
  it('parseRosterText 支持 2/3/4 列及默认年级/班级自动补齐并跳过表头', () => {
    const raw = [
      '学号,姓名,年级,班级',
      '202401,张小明,2024级,计科1班',
      '202402,李思远,2024级,计科2班',
      '202403,王五,计科3班',
      '202404,赵六',
    ].join('\n');

    const parsed = parseRosterText(raw, { grade: '2024级', class_name: '计科1班' });
    expect(parsed).toEqual([
      { student_no: '202401', student_name: '张小明', grade: '2024级', class_name: '计科1班' },
      { student_no: '202402', student_name: '李思远', grade: '2024级', class_name: '计科2班' },
      { student_no: '202403', student_name: '王五', grade: '2024级', class_name: '计科3班' },
      { student_no: '202404', student_name: '赵六', grade: '2024级', class_name: '计科1班' },
    ]);
  });

  it('buildGradeClassTree 按自然序构建「年级 -> 同年级班级列表」级联树', () => {
    const roster = [
      { student_no: '1', student_name: 'A', grade: '2024级', class_name: '计科10班' },
      { student_no: '2', student_name: 'B', grade: '2024级', class_name: '计科2班' },
      { student_no: '3', student_name: 'C', grade: '2024级', class_name: '计科1班' },
      { student_no: '4', student_name: 'D', grade: '2023级', class_name: '软工1班' },
      { student_no: '5', student_name: 'E', grade: '2023级', class_name: '软工2班' },
    ];
    const tree = buildGradeClassTree(roster);
    expect(tree.hasClassification).toBe(true);
    expect(tree.grades).toEqual(['2023级', '2024级']);
    expect(tree.classesByGrade['2024级']).toEqual(['计科1班', '计科2班', '计科10班']);
    expect(tree.classesByGrade['2023级']).toEqual(['软工1班', '软工2班']);
  });

  it('formatRosterText 与 formatStudentClassLabel 往返保持年级与班级信息', () => {
    const roster = [
      { student_no: '202401', student_name: '张小明', grade: '2024级', class_name: '计科1班' },
      { student_no: '202402', student_name: '李思远' },
    ];
    const text = formatRosterText(roster);
    expect(text).toBe('202401,张小明,2024级,计科1班\n202402,李思远');
    const map = buildRosterMap(parseRosterText(text));
    expect(formatStudentClassLabel(map.get('202401'))).toBe('2024级 · 计科1班');
    expect(formatStudentClassLabel(map.get('202402'))).toBe('');
  });

  it('parseRosterText 按学号大小写不敏感去重，preserveRosterNotes 保留已有备注 (#133 #134)', () => {
    const raw = [
      'CS202401,张小明,2024级,计科1班',
      'cs202401,张小明更新,2024级,计科2班',
      '202402,李思远',
    ].join('\n');
    const parsed = parseRosterText(raw);
    expect(parsed).toHaveLength(2);
    expect(parsed[0]).toEqual({
      student_no: 'cs202401',
      student_name: '张小明更新',
      grade: '2024级',
      class_name: '计科2班',
    });

    const existing = [
      { student_no: 'CS202401', student_name: '张小明', note: '缓考复核' },
      { student_no: '202402', student_name: '李思远', note: '转专业' },
    ];
    const preserved = preserveRosterNotes(parsed, existing);
    expect(preserved[0].note).toBe('缓考复核');
    expect(preserved[1].note).toBe('转专业');
  });
});
