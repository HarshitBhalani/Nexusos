import { Alert } from 'antd';
import { useOnlineStatus } from '@/hooks/useOnlineStatus';

/** Global banner shown while the browser reports no connectivity. */
export function OfflineBanner() {
  const isOnline = useOnlineStatus();
  if (isOnline) {
    return null;
  }
  return (
    <Alert
      banner
      type="warning"
      role="status"
      title="You're offline. Changes can't be saved until your connection is back."
      style={{ position: 'sticky', top: 0, zIndex: 1100 }}
    />
  );
}
