import React from 'react';
import { Button, Empty } from 'antd';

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
    <div className="rounded-2xl border border-dashed border-slate-300 bg-white px-6 py-14">
      <Empty
        image={Empty.PRESENTED_IMAGE_SIMPLE}
        description={
          <div>
            <h2 className="text-base font-semibold text-slate-900">{title}</h2>
            <p className="mt-1 max-w-md text-sm text-slate-500">{description}</p>
          </div>
        }
      >
        {(actionLabel || secondaryLabel) && (
          <div className="flex items-center justify-center gap-3">
            {actionLabel && onAction && (
              <Button type="primary" onClick={onAction}>
                {actionLabel}
              </Button>
            )}
            {secondaryLabel && onSecondaryAction && (
              <Button onClick={onSecondaryAction}>{secondaryLabel}</Button>
            )}
          </div>
        )}
      </Empty>
    </div>
  );
}
