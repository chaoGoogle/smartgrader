import React, { useState } from 'react';
import { Alert, Button, Card, Input, Select, Switch, Tag } from 'antd';
import type { RuntimeSettings, TeacherProfile } from '../api/client';

interface SettingsPageProps {
  runtimeSettings: RuntimeSettings | null;
  currentUser: TeacherProfile;
  busy: boolean;
  onChangeSettings: (next: RuntimeSettings) => void;
  onSaveSettings: (newOcrToken: string, newLlmKey: string) => Promise<boolean>;
  onTestOcr: () => Promise<void>;
  onTestLlm: () => Promise<string[]>;
}

export function SettingsPage({
  runtimeSettings,
  currentUser,
  busy,
  onChangeSettings,
  onSaveSettings,
  onTestOcr,
  onTestLlm,
}: SettingsPageProps): React.ReactElement {
  const [newOcrToken, setNewOcrToken] = useState('');
  const [newLlmKey, setNewLlmKey] = useState('');
  // 连通性探测只锁当前按钮，不动全局 busy，避免整页表单禁用/恢复造成的闪烁。
  const [testing, setTesting] = useState<'ocr' | 'llm' | null>(null);
  // 探测成功后后端会返回已加载模型列表，供「模型名称」下拉选择。
  const [modelOptions, setModelOptions] = useState<string[]>([]);

  if (!runtimeSettings) {
    return (
      <Card bordered style={{ borderRadius: 14 }}>
        <div className="p-6 text-center text-sm text-slate-500">正在加载引擎配置…</div>
      </Card>
    );
  }

  const isAdmin = currentUser.role === 'admin';
  const disabled = !isAdmin || busy;

  const handleTestOcrClick = async () => {
    if (!isAdmin || testing) return;
    setTesting('ocr');
    try {
      await onTestOcr();
    } finally {
      setTesting(null);
    }
  };

  const handleTestLlmClick = async () => {
    if (!isAdmin || testing) return;
    setTesting('llm');
    try {
      setModelOptions(await onTestLlm());
    } finally {
      setTesting(null);
    }
  };

  const handleSave = async () => {
    if (!isAdmin) return;
    const ok = await onSaveSettings(newOcrToken, newLlmKey);
    if (ok) {
      setNewOcrToken('');
      setNewLlmKey('');
    }
  };

  return (
    <div className="space-y-6">
      {!isAdmin && (
        <Alert
          type="warning"
          showIcon
          message="当前为普通教师只读视图：仅系统管理员可修改全局 OCR 与大模型服务配置。"
        />
      )}

      <div className="grid grid-cols-1 gap-6 lg:grid-cols-2">
        {/* Card 1: OCR 转写服务 */}
        <Card
          bordered
          style={{ borderRadius: 14 }}
          title="OCR 转写服务"
          extra={
            <Button loading={testing === 'ocr'} disabled={!isAdmin || testing !== null} onClick={() => void handleTestOcrClick()}>
              测试 OCR 连通性
            </Button>
          }
        >
          <div className="space-y-4">
            <div>
              <label htmlFor="ocr-base-url" className="mb-1 block text-sm font-medium text-slate-700">
                服务地址
              </label>
              <Input
                id="ocr-base-url"
                disabled={disabled}
                value={runtimeSettings.paddleocr_vl_base_url}
                onChange={(e) =>
                  onChangeSettings({ ...runtimeSettings, paddleocr_vl_base_url: e.target.value })
                }
                placeholder="http://127.0.0.1:8080/layout-parsing"
                className="font-mono"
              />
            </div>

            <div>
              <label htmlFor="ocr-token" className="mb-1 block text-sm font-medium text-slate-700">
                访问 Token
              </label>
              <Input.Password
                id="ocr-token"
                disabled={disabled}
                value={newOcrToken}
                onChange={(e) => setNewOcrToken(e.target.value)}
                placeholder={
                  runtimeSettings.paddleocr_vl_token
                    ? `已配置（${runtimeSettings.paddleocr_vl_token}），留空保持不变`
                    : '自建本地服务可留空'
                }
                className="font-mono"
              />
            </div>

            <div className="space-y-3 pt-1">
              <div className="flex items-center justify-between text-sm text-slate-700">
                <span>启用离线仿真（Mock）模式</span>
                <Switch
                  disabled={disabled}
                  checked={runtimeSettings.paddleocr_vl_mock_mode}
                  onChange={(checked) =>
                    onChangeSettings({ ...runtimeSettings, paddleocr_vl_mock_mode: checked })
                  }
                />
              </div>
              <div className="flex items-center justify-between text-sm text-slate-700">
                <span>自动方向校正（Orientation）</span>
                <Switch
                  disabled={disabled}
                  checked={runtimeSettings.paddleocr_vl_use_orientation}
                  onChange={(checked) =>
                    onChangeSettings({ ...runtimeSettings, paddleocr_vl_use_orientation: checked })
                  }
                />
              </div>
              <div className="flex items-center justify-between text-sm text-slate-700">
                <span>纸张弯曲矫正（Unwarping）</span>
                <Switch
                  disabled={disabled}
                  checked={runtimeSettings.paddleocr_vl_use_unwarping}
                  onChange={(checked) =>
                    onChangeSettings({ ...runtimeSettings, paddleocr_vl_use_unwarping: checked })
                  }
                />
              </div>
            </div>
          </div>
        </Card>

        {/* Card 2: 语义大模型（LLM） */}
        <Card
          bordered
          style={{ borderRadius: 14 }}
          title="语义大模型（LLM）"
          extra={
            <Button loading={testing === 'llm'} disabled={!isAdmin || testing !== null} onClick={() => void handleTestLlmClick()}>
              测试大模型连通性
            </Button>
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
                placeholder="https://api.openai.com/v1"
                className="font-mono"
              />
            </div>

            <div>
              <label htmlFor="llm-model-name" className="mb-1 block text-sm font-medium text-slate-700">
                模型名称
              </label>
              {modelOptions.length > 0 ? (
                <Select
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
                />
              ) : (
                <Input
                  id="llm-model-name"
                  disabled={disabled}
                  value={runtimeSettings.llm_model_name}
                  onChange={(e) =>
                    onChangeSettings({ ...runtimeSettings, llm_model_name: e.target.value })
                  }
                  placeholder="例如：gpt-4o-mini / qwen-plus"
                  className="font-mono"
                />
              )}
              <p className="mt-1 text-xs text-slate-500">
                {modelOptions.length > 0
                  ? `已从服务读取到 ${modelOptions.length} 个模型，可直接下拉选择`
                  : '点击上方「测试大模型连通性」后可下拉选择服务已加载的模型'}
              </p>
            </div>

            <div>
              <label htmlFor="llm-api-key" className="mb-1 block text-sm font-medium text-slate-700">
                API Key
              </label>
              <Input.Password
                id="llm-api-key"
                disabled={disabled}
                value={newLlmKey}
                onChange={(e) => setNewLlmKey(e.target.value)}
                placeholder={
                  runtimeSettings.llm_api_key
                    ? `已配置（${runtimeSettings.llm_api_key}），留空保持不变`
                    : '请输入 API Key'
                }
                className="font-mono"
              />
            </div>

            <div className="flex items-center justify-between pt-1 text-sm text-slate-700">
              <span>启用大模型离线仿真（Mock）模式</span>
              <Switch
                disabled={disabled}
                checked={runtimeSettings.llm_mock_mode}
                onChange={(checked) =>
                  onChangeSettings({ ...runtimeSettings, llm_mock_mode: checked })
                }
              />
            </div>
          </div>
        </Card>
      </div>

      <div className="flex justify-end">
        <Button type="primary" size="large" loading={busy} disabled={!isAdmin} onClick={() => void handleSave()}>
          保存配置
        </Button>
      </div>

      {/* 紧凑型内置确定性验算插件只读列表 */}
      <Card
        bordered
        style={{ borderRadius: 14 }}
        title={`内置 L2 确定性验算器 (${runtimeSettings.verifier_plugins.length})`}
      >
        {runtimeSettings.verifier_plugins.length === 0 ? (
          <p className="text-sm text-slate-500">暂无已注册验算器</p>
        ) : (
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-3">
            {runtimeSettings.verifier_plugins.map((p) => (
              <div
                key={p.plugin_id}
                className="flex items-center justify-between rounded-xl border border-slate-200 bg-slate-50 px-3.5 py-2.5"
              >
                <div className="min-w-0 pr-2">
                  <div className="truncate text-sm font-medium text-slate-900">{p.name}</div>
                  <div className="truncate font-mono text-xs text-slate-500">{p.plugin_id}</div>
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
