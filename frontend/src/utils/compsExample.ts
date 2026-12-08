import type { QuestionPayload } from '../api/client';

/**
 * 计算机组成与结构经典 4 题模板：新建任务一键附带。
 * 覆盖本课程最典型的手写大题题型：
 * L1 简答对比（CISC/RISC）、L1 图框计算（Cache 直接映射）、
 * L2 二进制竖式（原码一位乘）、L3 电路画图（图 3.13 存储器扩展）。
 * 清单与验算参数同「题目与标准」页反推预置（ReverseEngineerRubricFromTier）保持一致。
 */
export const COMPS_EXAMPLE_QUESTIONS: QuestionPayload[] = [
  {
    order_index: 1,
    question_no: '第 1 题（简答）',
    title: 'CISC 与 RISC 对比简答题',
    capability_tier: 'L1_TEXT',
    max_score: 20,
    reference_image_id: null,
    diagram_as_scoring_point: false,
    verifier_plugin: null,
    verifier_params_json: {},
    checklist_items_json: [
      { id: 't1', label: '指令复杂度与字长', desc: 'CISC 复杂变长 vs RISC 精简定长', points: 5, mode: 'l1_semantic' },
      { id: 't2', label: '控制器实现方式', desc: 'CISC 微程序为主 vs RISC 硬布线为主', points: 5, mode: 'l1_semantic' },
      { id: 't3', label: '访存方式', desc: 'CISC 多指令访存 vs RISC 仅 Load/Store', points: 5, mode: 'l1_semantic' },
      { id: 't4', label: '通用寄存器数量', desc: 'CISC 寄存器少 vs RISC 通用寄存器多', points: 5, mode: 'l1_semantic' },
    ],
    custom_prompt: '',
    standard_answer:
      'CISC：指令复杂、字长变长，微程序控制为主，多指令访存，通用寄存器少；' +
      'RISC：指令精简、定长，硬布线控制为主，仅 Load/Store 访存，通用寄存器多。',
  },
  {
    order_index: 2,
    question_no: '第 2 题（Cache）',
    title: 'Cache 直接映射三格地址结构与总容量（原 18 题）',
    capability_tier: 'L1_DIAGRAM_CALC',
    max_score: 25,
    reference_image_id: null,
    diagram_as_scoring_point: true,
    verifier_plugin: 'cache_direct_map',
    verifier_params_json: {
      main_mem_addr_bits: 32,
      word_size_bits: 32,
      words_per_block: 4,
      cache_data_words: 4096,
      write_back: true,
    },
    checklist_items_json: [
      { id: 'd1', label: '三格地址结构框', desc: '画出 Tag(18) | Index(10) | Offset(4)', points: 5, mode: 'code_verify' },
      { id: 'd2', label: '位宽推导过程', desc: '块内 4 位、Cache 行号 10 位、主存标记 18 位', points: 8, mode: 'code_verify' },
      { id: 'd3', label: '标记阵列位宽', desc: '回写法含有效位(1)+脏位(1) -> 20 位/行', points: 6, mode: 'code_verify' },
      { id: 'd4', label: '总容量核算', desc: '128K位 + 20K位 = 148K位（18.5KB 等价）', points: 6, mode: 'code_verify' },
    ],
    custom_prompt: '',
    standard_answer:
      '主存字块标记 Tag=18 位 | Cache 行号 Index=10 位 | 字块内地址 Offset=4 位；' +
      '标记项=18+1+1=20 位/行（含有效位与回写脏位）；总容量=128K 位+20K 位=148K 位。',
  },
  {
    order_index: 3,
    question_no: '第 3 题（原码乘）',
    title: '原码一位乘双栏竖式（X=+0.1101, Y=+0.1011）',
    capability_tier: 'L2_BINARY_VERTICAL',
    max_score: 30,
    reference_image_id: null,
    diagram_as_scoring_point: false,
    verifier_plugin: 'sign_mag_mul',
    verifier_params_json: { x: '+0.1101', y: '+0.1011', guard_bits: 2 },
    checklist_items_json: [
      { id: 's1', label: '第 1~4 轮部分积加法与右移', desc: '每轮判断乘数末位(+X/+0)、加法与右移 1 位', points: 20, mode: 'code_verify' },
      { id: 's2', label: '乘积低位同步右移', desc: '4 轮右移低位拼接 1111', points: 4, mode: 'code_verify' },
      { id: 's3', label: '符号位异或与最终结论', desc: 'X0 ⊕ Y0 = 0（正数）及 X·Y = +0.10001111', points: 6, mode: 'code_verify' },
    ],
    custom_prompt: '',
    standard_answer:
      '逐轮按乘数末位 +X/+0 累加并右移，低位同步右移拼接 1111；' +
      '符号位 X0 ⊕ Y0 = 0，最终 X·Y = +0.10001111。',
  },
  {
    order_index: 4,
    question_no: '第 4 题（图 3.13）',
    title: '字位同时扩展及 CPU 连接图（图 3.13）',
    capability_tier: 'L3_CIRCUIT_DRAWING',
    max_score: 25,
    reference_image_id: null,
    diagram_as_scoring_point: true,
    verifier_plugin: null,
    verifier_params_json: {},
    checklist_items_json: [
      { id: 'c1', label: '[AI预检] 芯片数量与规格', desc: '画出 8 片 16K×4 位芯片并两两分组（4组×2片组成64K×8）', points: 5, mode: 'ai_precheck' },
      { id: 'c2', label: '[AI预检] 2/4 译码器与高位', desc: '画出 2/4 译码器且输入端正确标明接 CPU 的 A15、A14', points: 5, mode: 'ai_precheck' },
      { id: 'c3', label: '[目视核线] 4 组 /CS 片选连线', desc: '译码器输出 0/1/2/3 分别连至①②、③④、⑤⑥、⑦⑧ 的 /CS', points: 5, mode: 'human_visual' },
      { id: 'c4', label: '[目视核线] A0~A13 与 /WE 并联', desc: '低 14 位地址线 A0~A13 及写使能 /WE 全部并联接入 8 片芯片', points: 5, mode: 'human_visual' },
      { id: 'c5', label: '[目视核线] D0~D7 高低 4 位分接', desc: '每组内两片芯片分别接入高 4 位 (D4~D7) 与低 4 位 (D0~D3)', points: 5, mode: 'human_visual' },
    ],
    custom_prompt: '',
    standard_answer:
      '8 片 16K×4 位芯片分 4 组（2 片/组组成 64K×8）；2/4 译码器输入接 A15、A14；' +
      '译码器输出 0~3 接各组 /CS；A0~A13 与 /WE 并联；每组两片分接高 4 位 D4~D7 与低 4 位 D0~D3。',
  },
];