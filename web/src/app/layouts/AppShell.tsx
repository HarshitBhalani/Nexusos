import {
  MenuFoldOutlined,
  MenuOutlined,
  MenuUnfoldOutlined,
  SafetyCertificateOutlined,
} from '@ant-design/icons';
import { useQueryClient } from '@tanstack/react-query';
import { Alert, Button, Drawer, Flex, Grid, Layout, Typography } from 'antd';
import { Link, Outlet, useNavigate } from 'react-router';
import { Breadcrumbs } from '@/components/navigation/Breadcrumbs';
import { SideNav } from '@/components/navigation/SideNav';
import { ThemeSwitcher } from '@/components/navigation/ThemeSwitcher';
import { TenantSwitcher } from '@/components/navigation/TenantSwitcher';
import { UserMenu } from '@/components/navigation/UserMenu';
import { WorkspaceSwitcher } from '@/components/navigation/WorkspaceSwitcher';
import { workspaceHomePath } from '@/constants/workspaces';
import { useWorkspaceParams } from '@/hooks/useWorkspaceParams';
import { NotificationBell } from '@/modules/notifications';
import { SetupBanner } from '@/modules/onboarding';
import { GlobalSearchTrigger } from '@/modules/search';
import { TourHost } from '@/modules/tours';
import { useSupportStore } from '@/stores/supportStore';
import { useUiStore } from '@/stores/uiStore';
import styles from './AppShell.module.css';

function Brand({ compact }: { compact: boolean }) {
  const { tenantSlug, workspace } = useWorkspaceParams();
  return (
    <Link
      to={workspaceHomePath(tenantSlug, workspace)}
      className={styles.brand}
      aria-label="NexusOS home"
    >
      <img src="/favicon.svg" alt="" width={28} height={28} />
      {!compact && <span className={styles.brandName}>NexusOS</span>}
    </Link>
  );
}

/** Main application frame: header, workspace sidebar (drawer on mobile), support mode banner, breadcrumbs and page outlet. */
export function AppShell() {
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const { tenantSlug } = useWorkspaceParams();
  const screens = Grid.useBreakpoint();
  const isMobile = screens.lg !== true;
  const collapsed = useUiStore((state) => state.siderCollapsed);
  const toggleSider = useUiStore((state) => state.toggleSider);
  const mobileNavOpen = useUiStore((state) => state.mobileNavOpen);
  const setMobileNavOpen = useUiStore((state) => state.setMobileNavOpen);
  const support = useSupportStore((state) => state.active);
  const exitSupport = useSupportStore((state) => state.exitSupport);

  return (
    <Layout className={styles.shell}>
      <a href="#main-content" className="nx-skip-link">
        Skip to content
      </a>
      {!isMobile && (
        <Layout.Sider
          width={240}
          collapsedWidth={72}
          collapsed={collapsed}
          trigger={null}
          className={styles.sider}
        >
          <div className={styles.siderBrand}>
            <Brand compact={collapsed} />
          </div>
          <nav aria-label="Main navigation" data-tour="nav">
            <SideNav collapsed={collapsed} />
          </nav>
        </Layout.Sider>
      )}
      {isMobile && (
        <Drawer
          placement="left"
          open={mobileNavOpen}
          onClose={() => {
            setMobileNavOpen(false);
          }}
          size={280}
          title={<Brand compact={false} />}
          styles={{ body: { padding: 8 } }}
        >
          <nav aria-label="Main navigation">
            <SideNav
              collapsed={false}
              onNavigate={() => {
                setMobileNavOpen(false);
              }}
            />
          </nav>
        </Drawer>
      )}
      <Layout>
        <Layout.Header className={styles.header}>
          <Flex align="center" gap={12}>
            {isMobile ? (
              <Button
                type="text"
                aria-label="Open navigation"
                icon={<MenuOutlined />}
                onClick={() => {
                  setMobileNavOpen(true);
                }}
              />
            ) : (
              <Button
                type="text"
                aria-label={collapsed ? 'Expand sidebar' : 'Collapse sidebar'}
                icon={collapsed ? <MenuUnfoldOutlined /> : <MenuFoldOutlined />}
                onClick={toggleSider}
              />
            )}
            {isMobile && <Brand compact />}
            <span data-tour="tenant-switcher">
              <TenantSwitcher />
            </span>
            <span data-tour="workspace-switcher">
              <WorkspaceSwitcher />
            </span>
          </Flex>
          <Flex align="center" gap={12}>
            <GlobalSearchTrigger />
            <NotificationBell />
            <ThemeSwitcher />
            <span data-tour="user-menu">
              <UserMenu />
            </span>
          </Flex>
        </Layout.Header>
        <Layout.Content id="main-content" className={styles.content} tabIndex={-1}>
          {support !== null && (
            <Alert
              type={support.scope === 'read' ? 'info' : 'warning'}
              icon={<SafetyCertificateOutlined />}
              showIcon
              style={{ marginBottom: 12 }}
              title={`Support mode (${support.scope === 'read' ? 'Read-only' : 'Read & Write'}) — ${support.tenantName}`}
              description={`Grant expires ${new Date(support.expiresAt).toLocaleString()}. Every request is audited under platform support.`}
              action={
                <Button
                  size="small"
                  onClick={() => {
                    exitSupport();
                    void queryClient.invalidateQueries({ queryKey: ['me', 'permissions'] });
                    void navigate('/platform/support-access');
                  }}
                >
                  Exit support mode
                </Button>
              }
            />
          )}
          <div className={styles.breadcrumbs}>
            <Breadcrumbs />
          </div>
          <SetupBanner tenantSlug={tenantSlug} />
          <Outlet />
        </Layout.Content>
        <Layout.Footer className={styles.footer}>
          <Typography.Text type="secondary">NexusOS</Typography.Text>
        </Layout.Footer>
      </Layout>
      <TourHost />
    </Layout>
  );
}
