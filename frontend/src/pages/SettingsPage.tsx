import React, { useState } from 'react';
import { RuntimeSettings, TeacherProfile } from '../api/client';

interface SettingsPageProps {
  runtimeSettings: RuntimeSettings | null;
  currentUser: TeacherProfile;
  busy: boolean;
  onChangeSettings: (next: RuntimeSettings) => void;
  onSaveSettings: (newOcrToken: string, newLlmKey: string) => Promise<boolean>;
  onTestOcr: () => Promise<void>;
  onTestLlm: () => Promise<void>;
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

  if (!runtimeSettings) {
    return (
      <div className="rounded-xl border border-slate-200 bg-white p-8 text-center text-sm text-slate-500">
        正在加载引擎配置…
      </div>
    );
  }

  const isAdmin = currentUser.role === 'admin';
  const disabled = !isAdmin || busy;

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!isAdmin) return;
    const ok = await onSaveSettings(newOcrToken, newLlmKey);
    if (ok) {
      setNewOcrToken('');
      setNewLlmKey('');
    }
  };

  return (
    <form onSubmit={(e) => void handleSave(e)} className="space-y-6">
      {!isAdmin && (
        <div className="rounded-xl border border-amber-200 bg-amber-50 px-4 py-3 text-sm text-amber-900">
          当前为普通教师只读视图：仅系统管理员可修改全局 OCR 与大模型服务配置。
        </div>
      )}

      <div className="grid grid-cols-1 gap-6 lg:grid-cols-2">
        {/* Card 1: OCR 转写服务 */}
        <section className="flex flex-col rounded-xl border border-slate-200 bg-white p-6">
          <div className="mb-4 flex items-center justify-between border-b border-slate-200 pb-3">
            <h2 className="text-base font-semibold text-slate-900">OCR 转写服务</h2>
            <button
              type="button"
              disabled={disabled}
              onClick={() => void onTestOcr()}
              className="rounded-lg border border-slate-300 bg-white px-3 py-1.5 text-sm font-medium text-slate-700 hover:bg-slate-50 disabled:cursor-not-allowed disabled:opacity-50"
            >
              测试 OCR 连通性
            </button>
          </div>

          <div className="space-y-4">
            <div>
              <label
                htmlFor="ocr-base-url"
                className="mb-1 block text-sm font-medium text-slate-700"
              >
                服务地址
              </label>
              <input
                id="ocr-base-url"
                disabled={disabled}
                value={runtimeSettings.paddleocr_vl_base_url}
                onChange={(e) =>
                  onChangeSettings({ ...runtimeSettings, paddleocr_vl_base_url: e.target.value })
                }
                placeholder="http://127.0.0.1:8080/layout-parsing"
                className="w-full rounded-lg border border-slate-300 px-3 py-2 font-mono text-sm focus:border-indigo-500 focus:outline-none focus:ring-1 focus:ring-indigo-500 disabled:bg-slate-100"
              />
            </div>

            <div>
              <label htmlFor="ocr-token" className="mb-1 block text-sm font-medium text-slate-700">
                访问 Token
              </label>
              <input
                id="ocr-token"
                type="password"
                disabled={disabled}
                value={newOcrToken}
                onChange={(e) => setNewOcrToken(e.target.value)}
                placeholder={
                  runtimeSettings.paddleocr_vl_token
                    ? `已配置（${runtimeSettings.paddleocr_vl_token}），留空保持不变`
                    : '自建本地服务可留空'
                }
                className="w-full rounded-lg border border-slate-300 px-3 py-2 font-mono text-sm focus:border-indigo-500 focus:outline-none focus:ring-1 focus:ring-indigo-500 disabled:bg-slate-100"
              />
            </div>

            <div className="space-y-2.5 pt-1">
              <label className="flex cursor-pointer items-center gap-2.5 text-sm text-slate-700">
                <input
                  type="checkbox"
                  disabled={disabled}
                  checked={runtimeSettings.paddleocr_vl_mock_mode}
                  onChange={(e) =>
                    onChangeSettings({
                      ...runtimeSettings,
                      paddleocr_vl_mock_mode: e.target.checked,
                    })
                  }
                  className="h-4 w-4 rounded border-slate-300 text-indigo-600 focus:ring-indigo-500"
                />
                启用离线仿真（Mock）模式
              </label>

              <label className="flex cursor-pointer items-center gap-2.5 text-sm text-slate-700">
                <input
                  type="checkbox"
                  disabled={disabled}
                  checked={runtimeSettings.paddleocr_vl_use_orientation}
                  onChange={(e) =>
                    onChangeSettings({
                      ...runtimeSettings,
                      paddleocr_vl_use_orientation: e.target.checked,
                    })
                  }
                  className="h-4 w-4 rounded border-slate-300 text-indigo-600 focus:ring-indigo-500"
                />
                自动方向校正（Orientation）
              </label>

              <label className="flex cursor-pointer items-center gap-2.5 text-sm text-slate-700">
                <input
                  type="checkbox"
                  disabled={disabled}
                  checked={runtimeSettings.paddleocr_vl_use_unwarping}
                  onChange={(e) =>
                    onChangeSettings({
                      ...runtimeSettings,
                      paddleocr_vl_use_unwarping: e.target.checked,
                    })
                  }
                  className="h-4 w-4 rounded border-slate-300 text-indigo-600 focus:ring-indigo-500"
                />
                纸张弯曲矫正（Unwarping）
              </label>
            </div>
          </div>
        </section>

        {/* Card 2: 语义大模型（LLM） */}
        <section className="flex flex-col rounded-xl border border-slate-200 bg-white p-6">
          <div className="mb-4 flex items-center justify-between border-b border-slate-200 pb-3">
            <h2 className="text-base font-semibold text-slate-900">语义大模型（LLM）</h2>
            <button
              type="button"
              disabled={disabled}
              onClick={() => void onTestLlm()}
              className="rounded-lg border border-slate-300 bg-white px-3 py-1.5 text-sm font-medium text-slate-700 hover:bg-slate-50 disabled:cursor-not-allowed disabled:opacity-50"
            >
              测试大模型连通性
            </button>
          </div>

          <div className="space-y-4">
            <div>
              <label
                htmlFor="llm-base-url"
                className="mb-1 block text-sm font-medium text-slate-700"
              >
                接口地址（OpenAI 兼容）
              </label>
              <input
                id="llm-base-url"
                disabled={disabled}
                value={runtimeSettings.llm_api_base_url}
                onChange={(e) =>
                  onChangeSettings({ ...runtimeSettings, llm_api_base_url: e.target.value })
                }
                placeholder="https://api.openai.com/v1"
                className="w-full rounded-lg border border-slate-300 px-3 py-2 font-mono text-sm focus:border-indigo-500 focus:outline-none focus:ring-1 focus:ring-indigo-500 disabled:bg-slate-100"
              />
            </div>

            <div>
              <label
                htmlFor="llm-model-name"
                className="mb-1 block text-sm font-medium text-slate-700"
              >
                模型名称
              </label>
              <input
                id="llm-model-name"
                disabled={disabled}
                value={runtimeSettings.llm_model_name}
                onChange={(e) =>
                  onChangeSettings({ ...runtimeSettings, llm_model_name: e.target.value })
                }
                placeholder="例如：gpt-4o-mini / qwen-plus"
                className="w-full rounded-lg border border-slate-300 px-3 py-2 font-mono text-sm focus:border-indigo-500 focus:outline-none focus:ring-1 focus:ring-indigo-500 disabled:bg-slate-100"
              />
            </div>

            <div>
              <label
                htmlFor="llm-api-key"
                className="mb-1 block text-sm font-medium text-slate-700"
              >
                API Key
              </label>
              <input
                id="llm-api-key"
                type="password"
                disabled={disabled}
                value={newLlmKey}
                onChange={(e) => setNewLlmKey(e.target.value)}
                placeholder={
                  runtimeSettings.llm_api_key
                    ? `已配置（${runtimeSettings.llm_api_key}），留空保持不变`
                    : '请输入 API Key'
                }
                className="w-full rounded-lg border border-slate-300 px-3 py-2 font-mono text-sm focus:border-indigo-500 focus:outline-none focus:ring-1 focus:ring-indigo-500 disabled:bg-slate-100"
              />
            </div>

            <div className="pt-1">
              <label className="flex cursor-pointer items-center gap-2.5 text-sm text-slate-700">
                <input
                  type="checkbox"
                  disabled={disabled}
                  checked={runtimeSettings.llm_mock_mode}
                  onChange={(e) =>
                    onChangeSettings({ ...runtimeSettings, llm_mock_mode: e.target.checked })
                  }
                  className="h-4 w-4 rounded border-slate-300 text-indigo-600 focus:ring-indigo-500"
                />
                启用大模型离线仿真（Mock）模式
              </label>
            </div>
          </div>
        </section>
      </div>

      {/* 底部保存按钮 */}
      <div className="flex justify-end">
        <button
          type="submit"
          disabled={disabled}
          className="rounded-lg bg-indigo-600 px-5 py-2.5 text-sm font-semibold text-white hover:bg-indigo-700 disabled:cursor-not-allowed disabled:opacity-50"
        >
          保存配置
        </button>
      </div>

      {/* 紧凑型内置确定性验算插件只读列表 */}
      <section className="rounded-xl border border-slate-200 bg-white p-5">
        <h2 className="mb-3 text-sm font-semibold text-slate-900">
          内置 L2 确定性验算器 ({runtimeSettings.verifier_plugins.length})
        </h2>
        {runtimeSettings.verifier_plugins.length === 0 ? (
          <p className="text-sm text-slate-500">暂无已注册验算器</p>
        ) : (
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-3">
            {runtimeSettings.verifier_plugins.map((p) => (
              <div
                key={p.plugin_id}
                className="flex items-center justify-between rounded-lg border border-slate-200 bg-slate-50 px-3.5 py-2.5"
              >
                <div className="min-w-0 pr-2">
                  <div className="truncate text-sm font-medium text-slate-900">{p.name}</div>
                  <div className="truncate font-mono text-xs text-slate-500">{p.plugin_id}</div>
                </div>
                <span className="shrink-0 rounded-full bg-emerald-100 px-2.5 py-0.5 text-xs font-medium text-emerald-700">
                  已启用
                </span>
              </div>
            ))}
          </div>
        )}
      </section>
    </form>
  );
}
