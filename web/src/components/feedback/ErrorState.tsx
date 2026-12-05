import {
  ApiOutlined,
  ClockCircleOutlined,
  CloudServerOutlined,
  DisconnectOutlined,
  FileSearchOutlined,
  LockOutlined,
  StopOutlined,
  ThunderboltOutlined,
  ToolOutlined,
  WarningOutlined,
} from '@ant-design/icons';
import { Button, Flex, Result, Space, Typography } from 'antd';
import type { ReactNode } from 'react';
import { useNavigate } from 'react-router';
import { DEFAULT_HOME_PATH } from '@/constants/workspaces';
import { ERROR_CATALOG, type ErrorKind } from './errorCatalog';

const ICONS: Readonly<Record<ErrorKind, ReactNode>> = {
  unauthorized: <LockOutlined />,
  forbidden: <StopOutlined />,
  'not-found': <FileSearchOutlined />,
  timeout: <ClockCircleOutlined />,
  'rate-limited': <ThunderboltOutlined />,
  server: <WarningOutlined />,
  'bad-gateway': <ApiOutlined />,
  unavailable: <ToolOutlined />,
  network: <CloudServerOutlined />,
  offline: <DisconnectOutlined />,
};

export interface ErrorStateProps {
  kind: ErrorKind;
  requestId?: string | undefined;
  /** Shown only for retryable errors. */
  onRetry?: (() => void) | undefined;
  /** Overrides the catalog description, e.g. with a server-provided message. */
  description?: string | undefined;
  /** Compact variant for errors inside a card instead of a full page. */
  compact?: boolean;
  /** Hide navigation actions, e.g. inside a small card. */
  showNavigation?: boolean;
}

/** Standard error presentation used by error pages, route boundaries and failed queries. */
export function ErrorState({
  kind,
  requestId,
  onRetry,
  description,
  compact = false,
  showNavigation = true,
}: ErrorStateProps) {
  const navigate = useNavigate();
  const entry = ERROR_CATALOG[kind];
  const statusLabel = entry.status === undefined ? undefined : `Error ${String(entry.status)}`;

  const actions: ReactNode[] = [];
  if (entry.retryable && onRetry !== undefined) {
    actions.push(
      <Button key="retry" type="primary" onClick={onRetry}>
        Try again
      </Button>,
    );
  }
  if (showNavigation) {
    actions.push(
      <Button
        key="back"
        onClick={() => {
          void navigate(-1);
        }}
      >
        Go back
      </Button>,
      <Button
        key="home"
        type={actions.length === 0 ? 'primary' : 'default'}
        onClick={() => {
          void navigate(DEFAULT_HOME_PATH);
        }}
      >
        Go to dashboard
      </Button>,
    );
  }

  return (
    <Result
      role="alert"
      icon={
        <span style={{ fontSize: compact ? 40 : 64, color: 'var(--nx-color-primary)' }}>
          {ICONS[kind]}
        </span>
      }
      title={entry.title}
      subTitle={
        <Flex vertical gap={4} align="center">
          {statusLabel !== undefined && (
            <Typography.Text type="secondary">{statusLabel}</Typography.Text>
          )}
          <Typography.Text>{description ?? entry.description}</Typography.Text>
          {requestId !== undefined && (
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              Request ID:{' '}
              <Typography.Text code copyable className="nx-mono" style={{ fontSize: 12 }}>
                {requestId}
              </Typography.Text>
            </Typography.Text>
          )}
        </Flex>
      }
      extra={actions.length > 0 ? <Space wrap>{actions}</Space> : undefined}
    />
  );
}
