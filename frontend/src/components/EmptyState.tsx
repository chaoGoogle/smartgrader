import React from 'react';
import { Empty } from 'antd';
import { GlassButton, GlassCard } from './liquid-glass';

interface EmptyStateProps {
  title: string;
  description: string;
  actionLabel?: string;
  onAction?: () => void;
  secondaryLabel?: string;
  onSecondaryAction?: () => void;
}

export function EmptyState({
  title,
  description,
  actionLabel,
  onAction,
  secondaryLabel,
  onSecondaryAction,
}: EmptyStateProps): React.ReactElement {
  return (
    <div className="lg-kpi-stage-blue rounded-3xl p-4">
      <GlassCard blur={4} tint={0.85} className="px-6 py-14">
        <Empty
          image={Empty.PRESENTED_IMAGE_SIMPLE}
          description={
            <div>
              <h2 className="text-base font-semibold text-slate-900">{title}</h2>
              <p className="mx-auto mt-1 max-w-md text-sm text-slate-600">{description}</p>
            </div>
          }
        >
          {(actionLabel || secondaryLabel) && (
            <div className="flex items-center justify-center gap-3">
              {actionLabel && onAction && (
                <GlassButton
                  material="tinted"
                  size="md"
                  className="bg-[#3291ff] text-white"
                  onClick={onAction}
                >
                  {actionLabel}
                </GlassButton>
              )}
              {secondaryLabel && onSecondaryAction && (
                <GlassButton size="md" onClick={onSecondaryAction}>
                  {secondaryLabel}
                </GlassButton>
              )}
            </div>
          )}
        </Empty>
      </GlassCard>
    </div>
  );
}
