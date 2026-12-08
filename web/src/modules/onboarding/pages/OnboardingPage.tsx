import { useQuery, useQueryClient } from '@tanstack/react-query';
import { App, Button, Card, Col, Flex, Grid, Result, Row, Steps, Typography } from 'antd';
import { useCallback, useMemo, type ComponentType } from 'react';
import { useNavigate, useParams, useSearchParams } from 'react-router';
import { ApiErrorState } from '@/components/feedback/ApiErrorState';
import { FullPageLoader } from '@/components/feedback/FullPageLoader';
import { ThemeSwitcher } from '@/components/navigation/ThemeSwitcher';
import { UserMenu } from '@/components/navigation/UserMenu';
import { permissionsQueryKey } from '@/hooks/usePermission';
import { useAuthStore } from '@/stores/authStore';
import {
  isStepKey,
  onboardingApi,
  onboardingKeys,
  type OnboardingState,
  type StepKey,
  type WizardPosition,
} from '../api/onboardingApi';
import { BranchesStep, CustomersStep, EntitiesStep, ProductsStep } from '../components/RecordSteps';
import { ReviewStep } from '../components/ReviewStep';
import { TeamStep } from '../components/TeamStep';
import { BusinessProfileStep, ModulesStep, PreferencesStep } from '../components/TenantSteps';
import { WizardContext, type WizardContextValue } from '../hooks/useWizard';
import { STATUS_LABEL, STEP_INFO, nextPosition, resumePosition } from '../model/steps';

const STEP_COMPONENTS: Readonly<Record<StepKey, ComponentType>> = {
  business_profile: BusinessProfileStep,
  entities_tax: EntitiesStep,
  branches: BranchesStep,
  modules: ModulesStep,
  products: ProductsStep,
  customers: CustomersStep,
  team: TeamStep,
  preferences: PreferencesStep,
};

type AntStepStatus = 'wait' | 'process' | 'finish' | 'error';

function stepStatus(state: OnboardingState, key: string, position: WizardPosition): AntStepStatus {
  const step = state.steps.find((s) => s.key === key);
  if (step?.status === 'action_required') {
    return 'error';
  }
  if (key === position) {
    return 'process';
  }
  return step?.status === 'completed' || step?.status === 'skipped' ? 'finish' : 'wait';
}

function Wizard({ state, tenantSlug }: { state: OnboardingState; tenantSlug: string }) {
  const [params, setParams] = useSearchParams();
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const { message } = App.useApp();
  const tenantId = useAuthStore((s) => s.tenant?.id);
  const setTenantStatus = useAuthStore((s) => s.setTenantStatus);
  const screens = Grid.useBreakpoint();
  const requested = params.get('step');
  const position: WizardPosition =
    requested === 'review' || isStepKey(requested) ? requested : resumePosition(state);

  const go = useCallback(
    (next: WizardPosition) => {
      setParams({ step: next });
    },
    [setParams],
  );

  const context = useMemo<WizardContextValue>(
    () => ({
      state,
      tenantSlug,
      go,
      advance: (next, from) => {
        queryClient.setQueryData(onboardingKeys.state, next);
        void queryClient.invalidateQueries({ queryKey: onboardingKeys.checklist });
        go(nextPosition(next, from));
      },
    }),
    [state, tenantSlug, go, queryClient],
  );

  const onLaunched = () => {
    setTenantStatus('active');
    void queryClient.invalidateQueries({ queryKey: permissionsQueryKey(tenantId) });
    void message.success('Your business is live. Welcome to NexusOS!');
    void navigate(`/t/${tenantSlug}/management/dashboard`, { replace: true });
  };

  const items = [
    ...state.steps
      .filter((step) => isStepKey(step.key))
      .map((step) => {
        const key = step.key as StepKey;
        return {
          key,
          title: STEP_INFO[key].title,
          status: stepStatus(state, key, position),
          description:
            step.status === 'pending'
              ? step.required
                ? undefined
                : 'Optional'
              : STATUS_LABEL[step.status],
        };
      }),
    {
      key: 'review',
      title: 'Review and launch',
      status: (position === 'review' ? 'process' : 'wait') as AntStepStatus,
      description: undefined,
    },
  ];
  const current = items.findIndex((item) => item.key === position);
  const Body = position === 'review' ? null : STEP_COMPONENTS[position];

  return (
    <WizardContext.Provider value={context}>
      <Row gutter={[24, 24]}>
        <Col xs={24} md={8} lg={7}>
          <nav aria-label="Setup steps">
            <Steps
              orientation={screens.md === true ? 'vertical' : 'horizontal'}
              size="small"
              current={current}
              onChange={(index) => {
                const item = items[index];
                if (item !== undefined) {
                  go(item.key as WizardPosition);
                }
              }}
              items={items.map(({ title, status, description }) => ({
                title,
                status,
                description,
              }))}
            />
          </nav>
        </Col>
        <Col xs={24} md={16} lg={17}>
          <Card>
            {Body === null ? <ReviewStep onLaunched={onLaunched} /> : <Body key={position} />}
          </Card>
        </Col>
      </Row>
    </WizardContext.Provider>
  );
}

/**
 * Guided setup (docs/08): each step writes real records through the normal endpoints and the
 * server checks they exist before the step counts as done. Progress and drafts live on the
 * server, so the wizard resumes where anyone left off, on any device.
 */
export function OnboardingPage() {
  const { tenantSlug = '' } = useParams();
  const tenantName = useAuthStore((state) => state.tenant?.name);
  const navigate = useNavigate();
  const state = useQuery({ queryKey: onboardingKeys.state, queryFn: onboardingApi.state });

  let body;
  if (state.isPending) {
    body = <FullPageLoader label="Loading setup…" />;
  } else if (state.isError) {
    body = (
      <ApiErrorState
        error={state.error}
        onRetry={() => {
          void state.refetch();
        }}
      />
    );
  } else if (state.data.tenant_status !== 'onboarding') {
    body = (
      <Result
        status="success"
        title="Your business is set up"
        subTitle="Anything you skipped is on the checklist on your dashboard."
        extra={
          <Button
            type="primary"
            onClick={() => {
              void navigate(`/t/${tenantSlug}/management/dashboard`);
            }}
          >
            Go to the dashboard
          </Button>
        }
      />
    );
  } else {
    body = <Wizard state={state.data} tenantSlug={tenantSlug} />;
  }

  return (
    <div
      style={{ minHeight: '100vh', padding: '16px 24px 48px', maxWidth: 1200, margin: '0 auto' }}
    >
      <Flex
        component="header"
        justify="space-between"
        align="center"
        gap={12}
        style={{ marginBottom: 24 }}
      >
        <div>
          <Typography.Text type="secondary">NexusOS</Typography.Text>
          <Typography.Title level={2} style={{ margin: 0 }}>
            Set up {tenantName ?? 'your business'}
          </Typography.Title>
        </div>
        <Flex align="center" gap={12}>
          <ThemeSwitcher />
          <UserMenu />
        </Flex>
      </Flex>
      <main id="main-content">{body}</main>
    </div>
  );
}
