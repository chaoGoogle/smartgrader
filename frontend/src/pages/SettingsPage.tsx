import React, { useEffect, useRef, useState } from 'react';
import { Alert, AutoComplete, Card, Input, InputNumber, Tag } from 'antd';
import type { ConnectionProbe, ProbeOverridePayload, RuntimeSettings, TeacherProfile } from '../api/client';
import { GlassButton } from '../components/liquid-glass';
import { Switch } from '../components/liquid-glass/controls/Switch';

interface SettingsPageProps {
  runtimeSettings: RuntimeSettings | null;
  currentUser: TeacherProfile;
  busy: boolean;
  onChangeSettings: (next: RuntimeSettings) => void;
  onSaveSettings: (newLlmKey: string, clearLlmKey?: boolean) => Promise<boolean>;
  onTestOcr: (override?: ProbeOverridePayload) => Promise<ConnectionProbe | null>;
  onTestLlm: (override?: ProbeOverridePayload) => Promise<ConnectionProbe | null>;
  onOpenLogs?: () => void;
  startupAnimEnabled?: boolean;
  onToggleStartupAnim?: (enabled: boolean) => void;
  onPreviewStartupAnim?: () => void;
}

export function SettingsPage({
  runtimeSettings,
  currentUser,
  busy,
  onChangeSettings,
  onSaveSettings,
  onTestOcr,
  onTestLlm,
  onOpenLogs,
  startupAnimEnabled = true,
  onToggleStartupAnim,
  onPreviewStartupAnim,
}: SettingsPageProps): React.ReactElement {
  const [newLlmKey, setNewLlmKey] = useState('');
  const [clearLlmKey, setClearLlmKey] = useState(false);
  // 连通性探测只锁当前按钮，不动全局 busy，避免整页表单禁用/恢复造成的闪烁。
  const [testing, setTesting] = useState<'ocr' | 'llm' | null>(null);
  // 探测成功后后端会返回已加载模型列表，供「模型名称」下拉选择。
  const [modelOptions, setModelOptions] = useState<string[]>([]);
  const [lastProbe, setLastProbe] = useState<{ target: 'ocr' | 'llm'; result: ConnectionProbe } | null>(null);
  const mountedRef = useRef(true);
  const probeSeqRef = useRef(0);
  const prevBaseUrlRef = useRef<string>(runtimeSettings?.llm_api_base_url ?? '');
  const latestSettingsRef = useRef<RuntimeSettings | null>(runtimeSettings);
  latestSettingsRef.current = runtimeSettings;

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      probeSeqRef.current += 1;
    };
  }, []);

  useEffect(() => {
    const nextUrl = runtimeSettings?.llm_api_base_url ?? '';
    if (nextUrl !== prevBaseUrlRef.current) {
      prevBaseUrlRef.current = nextUrl;
      probeSeqRef.current += 1;
      setTesting(null);
      setLastProbe(null);
      setModelOptions([]);
    }
  }, [runtimeSettings?.llm_api_base_url]);

  if (!runtimeSettings) {
    return (
      <Card>
        <div className="p-6 text-center text-sm text-slate-600">正在加载引擎配置…</div>
      </Card>
    );
  }

  const isAdmin = currentUser.role === 'admin';
  const disabled = !isAdmin || busy;

  const buildProbeOverride = (): ProbeOverridePayload => ({
    llm_api_base_url: runtimeSettings.llm_api_base_url,
    llm_model_name: runtimeSettings.llm_model_name,
    llm_timeout_seconds: runtimeSettings.llm_timeout_seconds,
    ...(clearLlmKey
      ? { llm_api_key: '' }
      : newLlmKey.trim()
        ? { llm_api_key: newLlmKey.trim() }
        : {}),
  });

  const handleTestOcrClick = async () => {
    if (!isAdmin || busy || testing) return;
    const reqSeq = ++probeSeqRef.current;
    const reqBaseUrl = runtimeSettings.llm_api_base_url;
    setTesting('ocr');
    try {
      const probe = await onTestOcr(buildProbeOverride());
      if (
        probe &&
        mountedRef.current &&
        reqSeq === probeSeqRef.current &&
        latestSettingsRef.current?.llm_api_base_url === reqBaseUrl
      ) {
        setLastProbe({ target: 'ocr', result: probe });
        if (probe.models && probe.models.length > 0) {
          setModelOptions(probe.models);
        }
      }
    } finally {
      if (mountedRef.current && reqSeq === probeSeqRef.current) {
        setTesting(null);
      }
    }
  };

  const handleTestLlmClick = async () => {
    if (!isAdmin || busy || testing) return;
    const reqSeq = ++probeSeqRef.current;
    const reqBaseUrl = runtimeSettings.llm_api_base_url;
    setTesting('llm');
    try {
      const probe = await onTestLlm(buildProbeOverride());
      if (
        probe &&
        mountedRef.current &&
        reqSeq === probeSeqRef.current &&
        latestSettingsRef.current?.llm_api_base_url === reqBaseUrl
      ) {
        setLastProbe({ target: 'llm', result: probe });
        const models = probe.models ?? [];
        setModelOptions(models);
        const latest = latestSettingsRef.current;
        if (latest && !latest.llm_model_name.trim() && models.length > 0) {
          onChangeSettings({ ...latest, llm_model_name: models[0] });
        }
      }
    } finally {
      if (mountedRef.current && reqSeq === probeSeqRef.current) {
        setTesting(null);
      }
    }
  };

  const handleSave = async () => {
    if (!isAdmin || busy || testing !== null) return;
    probeSeqRef.current += 1;
    const ok = await onSaveSettings(newLlmKey, clearLlmKey);
    if (ok && mountedRef.current) {
      setNewLlmKey('');
      setClearLlmKey(false);
    }
  };

  return (
    <div className="space-y-6">
      {!isAdmin && (
        <Alert
          type="warning"
          showIcon
          className="!rounded-2xl"
          message="当前为普通教师只读视图：仅系统管理员可修改全局 OCR 与大模型服务配置。"
        />
      )}

      {lastProbe && (
        <Alert
          type={
            !lastProbe.result.ok
              ? 'error'
              : lastProbe.result.model_matched === false || (lastProbe.result.models && lastProbe.result.models.length === 0)
                ? 'warning'
                : 'success'
          }
          showIcon
          closable
          onClose={() => setLastProbe(null)}
          className="!rounded-2xl"
          message={
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span className="font-medium">
                {lastProbe.target === 'ocr' ? 'OCR 连通性诊断' : '大模型连通性诊断'}：
                {lastProbe.result.ok ? '已连通' : '连接失败'}
                {typeof lastProbe.result.latency_ms === 'number' ? `（${lastProbe.result.latency_ms}ms）` : ''}
              </span>
              {onOpenLogs && (
                <GlassButton size="sm" onClick={onOpenLogs}>
                  查看运行日志
                </GlassButton>
              )}
            </div>
          }
          description={
            <div className="space-y-1 text-xs">
              <div>{lastProbe.result.detail}</div>
              {lastProbe.result.endpoint && (
                <div className="font-mono text-slate-600">探测地址：{lastProbe.result.endpoint}</div>
              )}
              {lastProbe.result.models && lastProbe.result.models.length > 0 && (
                <div className="flex flex-wrap items-center gap-1 pt-1">
                  <span className="text-slate-600">检测到模型：</span>
                  {lastProbe.result.models.slice(0, 8).map((m) => (
                    <Tag
                      key={m}
                      color={m === runtimeSettings.llm_model_name ? 'indigo' : 'default'}
                      className="cursor-pointer !rounded-lg"
                      onClick={() => !disabled && testing === null && onChangeSettings({ ...runtimeSettings, llm_model_name: m })}
                    >
                      {m}
                    </Tag>
                  ))}
                </div>
              )}
            </div>
          }
        />
      )}

      <div className="grid grid-cols-1 gap-6 lg:grid-cols-2">
        {/* Card 1: OCR 转写服务 */}
        <Card
          variant="outlined"
          title="OCR 转写服务"
          extra={
            <GlassButton
              size="sm"
              disabled={disabled || testing !== null}
              onClick={() => void handleTestOcrClick()}
            >
              {testing === 'ocr' ? '测试中…' : '测试 OCR 连通性'}
            </GlassButton>
          }
        >
          <div className="space-y-4">
            <div>
              <div className="mb-1 flex items-center justify-between gap-2">
                <label htmlFor="ocr-prompt" className="block text-sm font-medium text-slate-700">
                  OCR 转写系统提示词（留空用内置默认）
                </label>
                {!disabled && runtimeSettings.ocr_prompt.trim() !== '' && (
                  <button
                    type="button"
                    onClick={() => onChangeSettings({ ...runtimeSettings, ocr_prompt: '' })}
                    className="text-xs font-medium text-indigo-600 hover:text-indigo-700"
                  >
                    清空恢复默认
                  </button>
                )}
              </div>
              <Input.TextArea
                id="ocr-prompt"
                disabled={disabled}
                rows={4}
                value={runtimeSettings.ocr_prompt}
                onChange={(e) => onChangeSettings({ ...runtimeSettings, ocr_prompt: e.target.value })}
                placeholder="例如：你是一个高精度的中文手写与印刷体 OCR 转写引擎……"
              />
              <p className="mt-1 text-xs text-slate-600">
                OCR 直连下方大模型的多模态端点与 Key；此处提示词覆盖内置转写系统提示词。
              </p>
            </div>
            <div className="flex items-center justify-between gap-3 rounded-xl border border-slate-200 bg-slate-50 px-3.5 py-2.5">
              <div className="min-w-0">
                <div className="text-sm font-medium text-slate-800">上传前图片视觉无损瘦身</div>
                <p className="mt-0.5 text-xs text-slate-600">
                  开启后在浏览器端自动铺白底并等比压缩超大图（≤2560px），显著加快上传速度。
                </p>
              </div>
              <Switch
                size="sm"
                label=""
                disabled={disabled}
                checked={runtimeSettings.image_lossless_slim_enabled}
                onChange={(checked) =>
                  onChangeSettings({ ...runtimeSettings, image_lossless_slim_enabled: checked })
                }
              />
            </div>
          </div>
        </Card>

        {/* Card 2: 语义大模型（LLM） */}
        <Card
          variant="outlined"
          title="语义大模型（LLM）"
          extra={
            <GlassButton
              size="sm"
              disabled={disabled || testing !== null}
              onClick={() => void handleTestLlmClick()}
            >
              {testing === 'llm' ? '测试中…' : '测试大模型连通性'}
            </GlassButton>
          }
        >
          <div className="space-y-4">
            <div>
              <label htmlFor="llm-base-url" className="mb-1 block text-sm font-medium text-slate-700">
                接口地址（OpenAI 兼容）
              </label>
              <Input
                id="llm-base-url"
                disabled={disabled}
                value={runtimeSettings.llm_api_base_url}
                onChange={(e) =>
                  onChangeSettings({ ...runtimeSettings, llm_api_base_url: e.target.value })
                }
                placeholder="http://127.0.0.1:1234/v1"
                className="font-mono"
              />
              <p className="mt-1 text-xs text-slate-600">
                本地 LM Studio 推荐使用 <code className="rounded bg-slate-100 px-1">http://127.0.0.1:1234/v1</code>（系统会自动绕过代理并兼容省略 /v1 的地址）。
              </p>
            </div>

            <div>
              <label htmlFor="llm-model-name" className="mb-1 block text-sm font-medium text-slate-700">
                模型名称
              </label>
              <AutoComplete
                id="llm-model-name"
                disabled={disabled}
                className="w-full font-mono"
                value={runtimeSettings.llm_model_name}
                onChange={(v: string) =>
                  onChangeSettings({ ...runtimeSettings, llm_model_name: v })
                }
                options={Array.from(
                  new Set([runtimeSettings.llm_model_name, ...modelOptions]),
                )
                  .filter((m) => m.trim() !== '')
                  .map((m) => ({ value: m, label: m }))}
                placeholder="例如：qwen2.5-vl-7b / gpt-4o-mini（留空自动选用首个已加载模型，支持自由输入）"
                filterOption={(inputValue, option) =>
                  (option?.value ?? '').toLowerCase().includes(inputValue.toLowerCase())
                }
              />
              <p className="mt-1 text-xs text-slate-600">
                {modelOptions.length > 0
                  ? `已从服务读取到 ${modelOptions.length} 个模型，可下拉选择或直接手动输入自定义模型名`
                  : '点击上方「测试大模型连通性」后可下拉补全，也可直接输入自定义模型名'}
              </p>
            </div>

            <div>
              <div className="mb-1 flex items-center justify-between gap-2">
                <label htmlFor="llm-api-key" className="block text-sm font-medium text-slate-700">
                  API Key
                </label>
                {runtimeSettings.llm_api_key && !clearLlmKey && (
                  <button
                    type="button"
                    disabled={disabled}
                    onClick={() => {
                      setNewLlmKey('');
                      setClearLlmKey(true);
                    }}
                    className="text-xs font-medium text-rose-600 hover:text-rose-700 disabled:opacity-50"
                  >
                    清空已保存 Key
                  </button>
                )}
                {clearLlmKey && (
                  <span className="text-xs font-medium text-amber-700">
                    保存后将清空 Key（切回本地免密服务）
                  </span>
                )}
              </div>
              <Input.Password
                id="llm-api-key"
                disabled={disabled}
                value={newLlmKey}
                onChange={(e) => {
                  setNewLlmKey(e.target.value);
                  if (e.target.value.trim()) setClearLlmKey(false);
                }}
                placeholder={
                  clearLlmKey
                    ? '已标记清空，点击「保存配置」生效'
                    : runtimeSettings.llm_api_key
                      ? `已配置（${runtimeSettings.llm_api_key}），留空保持不变`
                      : '请输入 API Key（本地免密服务可留空）'
                }
                className="font-mono"
              />
            </div>

            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <div>
                <label htmlFor="llm-timeout-seconds" className="mb-1 block text-sm font-medium text-slate-700">
                  请求超时（秒）
                </label>
                <InputNumber
                  id="llm-timeout-seconds"
                  disabled={disabled}
                  min={10}
                  max={600}
                  step={10}
                  className="w-full font-mono"
                  value={runtimeSettings.llm_timeout_seconds ?? 120}
                  onChange={(v) =>
                    onChangeSettings({
                      ...runtimeSettings,
                      llm_timeout_seconds: typeof v === 'number' && Number.isFinite(v) ? v : 120,
                    })
                  }
                />
              </div>
              <div>
                <label htmlFor="llm-max-tokens" className="mb-1 block text-sm font-medium text-slate-700">
                  最大生成 Token（max_tokens）
                </label>
                <InputNumber
                  id="llm-max-tokens"
                  disabled={disabled}
                  min={256}
                  max={32768}
                  step={256}
                  className="w-full font-mono"
                  value={runtimeSettings.llm_max_tokens ?? 2048}
                  onChange={(v) =>
                    onChangeSettings({
                      ...runtimeSettings,
                      llm_max_tokens: typeof v === 'number' && Number.isFinite(v) ? v : 2048,
                    })
                  }
                />
              </div>
            </div>

            <div>
              <div className="mb-1 flex items-center justify-between gap-2">
                <label htmlFor="analyze-rubric-prompt" className="block text-sm font-medium text-slate-700">
                  AI 分析采分点提示词（留空用内置默认）
                </label>
                {!disabled && (runtimeSettings.analyze_rubric_prompt ?? '').trim() !== '' && (
                  <button
                    type="button"
                    onClick={() =>
                      onChangeSettings({ ...runtimeSettings, analyze_rubric_prompt: '' })
                    }
                    className="text-xs font-medium text-indigo-600 hover:text-indigo-700"
                  >
                    清空恢复默认
                  </button>
                )}
              </div>
              <Input.TextArea
                id="analyze-rubric-prompt"
                disabled={disabled}
                rows={4}
                value={runtimeSettings.analyze_rubric_prompt ?? ''}
                onChange={(e) =>
                  onChangeSettings({ ...runtimeSettings, analyze_rubric_prompt: e.target.value })
                }
                placeholder="例如：你是计算机组成原理阅卷专家，请根据题干、标准答案与参考图拆解采分核查清单……"
              />
              <p className="mt-1 text-xs text-slate-600">
                填写非空自定义内容时，将完整替换内置的「AI 分析采分点」系统提示词；留空则回退系统内置提示词。
              </p>
            </div>
          </div>
        </Card>
      </div>

      <div className="flex justify-end">
        <GlassButton
          material="tinted"
          size="lg"
          className="bg-[#3291ff] text-white"
          disabled={disabled || testing !== null}
          onClick={() => void handleSave()}
        >
          {busy ? '保存中…' : '保存配置'}
        </GlassButton>
      </div>

      {/* 界面体验与启动动画设置（所有教师均可自定义开关） */}
      <Card variant="outlined" title="界面体验与启动动画">
        <div className="flex flex-wrap items-center justify-between gap-4">
          <div className="min-w-0">
            <div className="text-sm font-semibold text-slate-900">
              开启「Welcome」启动动画
            </div>
            <p className="mt-1 text-xs text-slate-600">
              每次打开系统时播放默认 Welcome 手写与四芒星穿梭开场动画，按 Esc 或双击可立即跳过；关闭后下次启动直接进入工作台。
            </p>
          </div>
          <div className="flex items-center gap-3">
            {onPreviewStartupAnim && (
              <GlassButton size="sm" onClick={onPreviewStartupAnim}>
                立即预览动画
              </GlassButton>
            )}
            <Switch
              size="sm"
              label=""
              checked={startupAnimEnabled}
              onChange={(checked) => onToggleStartupAnim?.(checked)}
            />
          </div>
        </div>
      </Card>

      {/* 紧凑型内置确定性验算插件只读列表 */}
      <Card
        variant="outlined"
        title={`内置 L2 确定性验算器 (${runtimeSettings.verifier_plugins.length})`}
      >
        {runtimeSettings.verifier_plugins.length === 0 ? (
          <p className="text-sm text-slate-600">暂无已注册验算器</p>
        ) : (
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-3">
            {runtimeSettings.verifier_plugins.map((p) => (
              <div
                key={p.plugin_id}
                className="flex items-center justify-between rounded-xl border border-slate-200 bg-slate-50 px-3.5 py-2.5"
              >
                <div className="min-w-0 pr-2">
                  <div className="truncate text-sm font-medium text-slate-900">{p.name}</div>
                  <div className="truncate font-mono text-xs text-slate-600">{p.plugin_id}</div>
                </div>
                <Tag color="success" className="shrink-0">
                  已启用
                </Tag>
              </div>
            ))}
          </div>
        )}
      </Card>
    </div>
  );
}
