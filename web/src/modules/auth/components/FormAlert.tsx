import { Alert } from 'antd';

/** Form-level error/notice shown above the submit button; announced to screen readers. */
export function FormAlert({
  message,
  type = 'error',
}: {
  message: string | null | undefined;
  type?: 'error' | 'success' | 'info' | 'warning';
}) {
  if (message == null || message === '') {
    return null;
  }
  return (
    <Alert
      role={type === 'error' ? 'alert' : 'status'}
      type={type}
      showIcon
      title={message}
      style={{ marginBottom: 16 }}
    />
  );
}
