import { AutoComplete, Checkbox, Col, Form, Input, Row, Select, Skeleton, Typography } from 'antd';
import { z } from 'zod';
import { ApiErrorState } from '@/components/feedback/ApiErrorState';
import { zodRule } from '@/components/forms/formErrors';
import { WORKSPACE_INFO } from '@/constants/workspaces';
import { DATE_FORMATS, MODULE_KEYS, type ModuleKey } from '@/services/tenant/tenantApi';
import { useTenantStep } from '../hooks/useTenantStep';
import { INDIAN_STATES, MONTHS } from '../model/steps';
import { StepFrame } from './StepFrame';

function timeZones(): string[] {
  const zones = Intl.supportedValuesOf('timeZone');
  return zones.includes('Asia/Kolkata') ? zones : ['Asia/Kolkata', ...zones];
}

const TIME_ZONE_OPTIONS = timeZones().map((zone) => ({ value: zone, label: zone }));
const STATE_OPTIONS = INDIAN_STATES.map((state) => ({ value: state }));

const nameRule = z
  .string({ error: 'Enter the business name.' })
  .trim()
  .min(2, 'Use at least 2 characters.')
  .max(120, 'Use at most 120 characters.');
const stateRule = z
  .string({ error: 'Enter the state where the business is based.' })
  .trim()
  .min(1, 'Enter the state where the business is based.')
  .max(80, 'Use at most 80 characters.');
const cityRule = z.string().trim().max(80, 'Use at most 80 characters.').optional();

interface ProfileValues {
  name: string;
  state: string;
  city?: string;
  timezone: string;
}

const PROFILE_FIELDS = ['name', 'state', 'city', 'timezone'] as const;

function LoadingTenant({ error, retry }: { error: unknown; retry: () => void }) {
  return error === null ? (
    <Skeleton active />
  ) : (
    <ApiErrorState error={error} compact showNavigation={false} onRetry={retry} />
  );
}

export function BusinessProfileStep() {
  const [form] = Form.useForm<ProfileValues>();
  const { tenant, draft, draftStatus, onValuesChange, save } = useTenantStep(
    'business_profile',
    form,
    PROFILE_FIELDS,
    (values) => ({
      name: values.name.trim(),
      state: values.state.trim(),
      city: values.city === undefined || values.city.trim() === '' ? null : values.city.trim(),
      timezone: values.timezone,
    }),
  );

  return (
    <StepFrame
      stepKey="business_profile"
      primaryLabel="Save and continue"
      onPrimary={() => {
        form.submit();
      }}
      primaryLoading={save.isPending}
      error={save.isError ? save.error : undefined}
      draftStatus={draftStatus}
    >
      {tenant.data === undefined ? (
        <LoadingTenant
          error={tenant.error}
          retry={() => {
            void tenant.refetch();
          }}
        />
      ) : (
        <Form<ProfileValues>
          form={form}
          layout="vertical"
          requiredMark="optional"
          disabled={save.isPending}
          initialValues={{
            name: tenant.data.name,
            state: tenant.data.state ?? undefined,
            city: tenant.data.city ?? undefined,
            timezone: tenant.data.timezone,
            ...draft,
          }}
          onValuesChange={onValuesChange}
          onFinish={(values) => {
            save.mutate(values);
          }}
        >
          <Form.Item label="Business name" name="name" required rules={[zodRule(nameRule)]}>
            <Input autoComplete="organization" />
          </Form.Item>
          <Row gutter={12}>
            <Col xs={24} sm={12}>
              <Form.Item label="State" name="state" required rules={[zodRule(stateRule)]}>
                <AutoComplete
                  options={STATE_OPTIONS}
                  showSearch={{
                    filterOption: (input, option) =>
                      option?.value.toLowerCase().includes(input.toLowerCase()) ?? false,
                  }}
                />
              </Form.Item>
            </Col>
            <Col xs={24} sm={12}>
              <Form.Item label="City" name="city" rules={[zodRule(cityRule)]}>
                <Input autoComplete="address-level2" />
              </Form.Item>
            </Col>
          </Row>
          <Form.Item
            label="Time zone"
            name="timezone"
            required
            extra="Used for business days, reports and document dates."
          >
            <Select options={TIME_ZONE_OPTIONS} showSearch={{ optionFilterProp: 'label' }} />
          </Form.Item>
        </Form>
      )}
    </StepFrame>
  );
}

interface ModulesValues {
  enabled_modules: ModuleKey[];
}

export function ModulesStep() {
  const [form] = Form.useForm<ModulesValues>();
  const { tenant, draft, draftStatus, onValuesChange, save } = useTenantStep(
    'modules',
    form,
    ['enabled_modules'],
    (values) => ({ enabled_modules: values.enabled_modules }),
  );

  return (
    <StepFrame
      stepKey="modules"
      primaryLabel="Save and continue"
      onPrimary={() => {
        form.submit();
      }}
      primaryLoading={save.isPending}
      error={save.isError ? save.error : undefined}
      draftStatus={draftStatus}
    >
      {tenant.data === undefined ? (
        <LoadingTenant
          error={tenant.error}
          retry={() => {
            void tenant.refetch();
          }}
        />
      ) : (
        <Form<ModulesValues>
          form={form}
          layout="vertical"
          disabled={save.isPending}
          initialValues={{
            enabled_modules: tenant.data.settings.enabled_modules.filter((key): key is ModuleKey =>
              (MODULE_KEYS as readonly string[]).includes(key),
            ),
            ...draft,
          }}
          onValuesChange={onValuesChange}
          onFinish={(values) => {
            save.mutate({ enabled_modules: values.enabled_modules });
          }}
        >
          <Typography.Paragraph>
            <strong>{WORKSPACE_INFO.management.label}</strong> is always on:{' '}
            {WORKSPACE_INFO.management.summary.toLowerCase()} You can change this later in settings.
          </Typography.Paragraph>
          <Form.Item name="enabled_modules" label="Also turn on">
            <Checkbox.Group style={{ display: 'grid', gap: 12 }}>
              {MODULE_KEYS.map((key) => (
                <Checkbox key={key} value={key}>
                  <strong>{WORKSPACE_INFO[key].label}</strong>
                  <Typography.Text type="secondary">
                    {' '}
                    — {WORKSPACE_INFO[key].summary}
                  </Typography.Text>
                </Checkbox>
              ))}
            </Checkbox.Group>
          </Form.Item>
        </Form>
      )}
    </StepFrame>
  );
}

interface PreferencesValues {
  date_format: string;
  fy_start_month: number;
}

export function PreferencesStep() {
  const [form] = Form.useForm<PreferencesValues>();
  const { tenant, draft, draftStatus, onValuesChange, save } = useTenantStep(
    'preferences',
    form,
    ['date_format', 'fy_start_month'],
    (values) => ({ date_format: values.date_format, fy_start_month: values.fy_start_month }),
  );

  return (
    <StepFrame
      stepKey="preferences"
      primaryLabel="Save and continue"
      onPrimary={() => {
        form.submit();
      }}
      primaryLoading={save.isPending}
      error={save.isError ? save.error : undefined}
      draftStatus={draftStatus}
    >
      {tenant.data === undefined ? (
        <LoadingTenant
          error={tenant.error}
          retry={() => {
            void tenant.refetch();
          }}
        />
      ) : (
        <Form<PreferencesValues>
          form={form}
          layout="vertical"
          disabled={save.isPending}
          initialValues={{
            date_format: tenant.data.settings.date_format,
            fy_start_month: tenant.data.settings.fy_start_month,
            ...draft,
          }}
          onValuesChange={onValuesChange}
          onFinish={(values) => {
            save.mutate(values);
          }}
        >
          <Row gutter={12}>
            <Col xs={24} sm={12}>
              <Form.Item label="Date format" name="date_format">
                <Select
                  options={DATE_FORMATS.map((format) => ({ value: format, label: format }))}
                />
              </Form.Item>
            </Col>
            <Col xs={24} sm={12}>
              <Form.Item
                label="Financial year starts in"
                name="fy_start_month"
                extra="April for most Indian businesses."
              >
                <Select
                  options={MONTHS.map((month, index) => ({ value: index + 1, label: month }))}
                />
              </Form.Item>
            </Col>
          </Row>
        </Form>
      )}
    </StepFrame>
  );
}
