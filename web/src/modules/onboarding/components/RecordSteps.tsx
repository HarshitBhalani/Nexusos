import { CheckCircleFilled, PlusOutlined } from '@ant-design/icons';
import { useQuery } from '@tanstack/react-query';
import { Button, Card, Empty, Flex, List, Space, Tag, Typography } from 'antd';
import { useState } from 'react';
import { useNavigate } from 'react-router';
import { Can } from '@/components/access/Can';
import { ApiErrorState } from '@/components/feedback/ApiErrorState';
import { BranchFormModal } from '@/modules/settings/pages/BranchesPage';
import { EntityFormModal } from '@/modules/settings/pages/BusinessEntitiesPage';
import { branchesQueryKey, businessEntitiesQueryKey, tenantApi } from '@/services/tenant/tenantApi';
import { onboardingApi, onboardingKeys } from '../api/onboardingApi';
import { useWizard } from '../hooks/useWizard';
import { StepFrame } from './StepFrame';

function QueryError({ error, retry }: { error: Error; retry: () => void }) {
  return <ApiErrorState error={error} compact showNavigation={false} onRetry={retry} />;
}

export function EntitiesStep() {
  const entities = useQuery({
    queryKey: businessEntitiesQueryKey,
    queryFn: tenantApi.businessEntities,
  });
  const [adding, setAdding] = useState(false);
  const live = entities.data ?? [];

  return (
    <StepFrame stepKey="entities_tax">
      <Typography.Paragraph>
        A business entity is a legal registration you invoice under. Most businesses have one; add
        more if you bill under several GSTINs.
      </Typography.Paragraph>
      {entities.isError ? (
        <QueryError
          error={entities.error}
          retry={() => {
            void entities.refetch();
          }}
        />
      ) : (
        <List
          bordered
          loading={entities.isPending}
          locale={{ emptyText: <Empty description="No business entity yet." /> }}
          dataSource={live}
          renderItem={(entity) => (
            <List.Item>
              <Space wrap>
                <strong>{entity.legal_name}</strong>
                {entity.is_default && <Tag>Default</Tag>}
                <Typography.Text type="secondary" className="nx-mono">
                  {entity.tax_id ?? 'Not GST registered'}
                </Typography.Text>
              </Space>
            </List.Item>
          )}
        />
      )}
      <Button
        icon={<PlusOutlined />}
        style={{ marginTop: 12 }}
        onClick={() => {
          setAdding(true);
        }}
      >
        Add business entity
      </Button>
      {adding && (
        <EntityFormModal
          entity={null}
          makeDefault={live.length === 0}
          onClose={() => {
            setAdding(false);
          }}
        />
      )}
    </StepFrame>
  );
}

export function BranchesStep() {
  const branches = useQuery({ queryKey: branchesQueryKey, queryFn: tenantApi.branches });
  const entities = useQuery({
    queryKey: businessEntitiesQueryKey,
    queryFn: tenantApi.businessEntities,
  });
  const [adding, setAdding] = useState(false);
  const live = branches.data ?? [];

  return (
    <StepFrame stepKey="branches">
      <Typography.Paragraph>
        Each branch has its own stock, counters and documents. The default branch is used when no
        other branch is chosen.
      </Typography.Paragraph>
      {branches.isError ? (
        <QueryError
          error={branches.error}
          retry={() => {
            void branches.refetch();
          }}
        />
      ) : (
        <List
          bordered
          loading={branches.isPending}
          locale={{ emptyText: <Empty description="No branch yet." /> }}
          dataSource={live}
          renderItem={(branch) => (
            <List.Item>
              <Space wrap>
                <strong>{branch.name}</strong>
                <Typography.Text type="secondary" className="nx-mono">
                  {branch.code}
                </Typography.Text>
                {branch.is_default && <Tag>Default</Tag>}
                {branch.status === 'inactive' && <Tag>Inactive</Tag>}
              </Space>
            </List.Item>
          )}
        />
      )}
      <Button
        icon={<PlusOutlined />}
        style={{ marginTop: 12 }}
        disabled={entities.data?.length === 0}
        onClick={() => {
          setAdding(true);
        }}
      >
        Add branch
      </Button>
      {entities.data?.length === 0 && (
        <Typography.Paragraph type="secondary" style={{ marginTop: 8 }}>
          Add a business entity first: every branch belongs to one.
        </Typography.Paragraph>
      )}
      {adding && (
        <BranchFormModal
          branch={null}
          entities={entities.data}
          makeDefault={live.length === 0}
          onClose={() => {
            setAdding(false);
          }}
        />
      )}
    </StepFrame>
  );
}

interface DataStepLink {
  label: string;
  /** Path inside the management workspace. */
  path: string;
  permission: string;
  primary?: boolean;
}

/**
 * Products and customers are added on their real pages (the wizard links there; a banner
 * brings the user back). The checklist reports whether any exist yet.
 */
function DataStep({
  stepKey,
  checklistKey,
  intro,
  doneText,
  links,
}: {
  stepKey: 'products' | 'customers';
  checklistKey: string;
  intro: string;
  doneText: string;
  links: DataStepLink[];
}) {
  const { tenantSlug } = useWizard();
  const navigate = useNavigate();
  const checklist = useQuery({
    queryKey: onboardingKeys.checklist,
    queryFn: onboardingApi.checklist,
  });
  const done = checklist.data?.items.find((item) => item.key === checklistKey)?.done === true;

  return (
    <StepFrame stepKey={stepKey}>
      <Typography.Paragraph>{intro}</Typography.Paragraph>
      {done && (
        <Card size="small" style={{ marginBottom: 16 }}>
          <Space>
            <CheckCircleFilled style={{ color: 'var(--ant-color-success)' }} aria-hidden />
            {doneText}
          </Space>
        </Card>
      )}
      <Flex gap={12} wrap>
        {links.map((link) => (
          <Can key={link.path} permission={link.permission}>
            <Button
              type={link.primary === true ? 'primary' : 'default'}
              onClick={() => {
                void navigate(`/t/${tenantSlug}/management/${link.path}`);
              }}
            >
              {link.label}
            </Button>
          </Can>
        ))}
      </Flex>
    </StepFrame>
  );
}

export function ProductsStep() {
  return (
    <DataStep
      stepKey="products"
      checklistKey="products"
      intro="Add the products you sell with their units, tax class and price. Have a list already? Import it from a spreadsheet."
      doneText="You have added products."
      links={[
        {
          label: 'Add a product',
          path: 'catalog/products/new',
          permission: 'products.product.manage',
          primary: true,
        },
        {
          label: 'Import from a spreadsheet',
          path: 'data/imports',
          permission: 'products.product.manage',
        },
      ]}
    />
  );
}

export function CustomersStep() {
  return (
    <DataStep
      stepKey="customers"
      checklistKey="customers"
      intro="Add the customers you bill, with their GSTIN, credit terms and addresses. You can also import them from a spreadsheet."
      doneText="You have added customers."
      links={[
        {
          label: 'Add a customer',
          path: 'customers/new',
          permission: 'customers.customer.create',
          primary: true,
        },
        {
          label: 'Import from a spreadsheet',
          path: 'data/imports',
          permission: 'customers.customer.create',
        },
      ]}
    />
  );
}
