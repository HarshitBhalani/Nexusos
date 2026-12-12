import { PlusOutlined } from '@ant-design/icons';
import { keepPreviousData, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  Alert,
  App,
  Button,
  Card,
  Checkbox,
  Empty,
  Form,
  Input,
  Modal,
  Select,
  Space,
  Tag,
} from 'antd';
import { useState } from 'react';
import { Can } from '@/components/access/Can';
import { NxPageHeader } from '@/components/common/NxPageHeader';
import { NxStatusBadge } from '@/components/common/NxStatusBadge';
import { applyServerFieldErrors } from '@/components/forms/formErrors';
import { FilterSelect } from '@/components/tables/NxFilterBar';
import { NxDataTable, type NxColumn } from '@/components/tables/NxDataTable';
import type { ListSpec } from '@/components/tables/listState';
import { useListState } from '@/components/tables/useListState';
import { useMyBranches } from '@/hooks/useMyBranches';
import { usePermission } from '@/hooks/usePermission';
import { teamApi, teamKeys } from '@/modules/team/api/teamApi';
import { toApiError } from '@/services/api';
import { deliveryApi, deliveryKeys, type Driver } from '../api/deliveryApi';

const DRIVER_LIST: ListSpec = {
  filters: ['branch_id', 'active'],
  defaultSort: 'name',
};

export function DriversPage() {
  const { message } = App.useApp();
  const qc = useQueryClient();
  const list = useListState(DRIVER_LIST);
  const branches = useMyBranches();
  const canViewTeam = usePermission('team.member.view');

  const [editing, setEditing] = useState<Driver | null>(null);
  const [modalOpen, setModalOpen] = useState(false);
  const [formError, setFormError] = useState<string | null>(null);
  const [form] = Form.useForm<{
    membership_id?: string | null;
    name: string;
    phone: string;
    vehicle_number: string;
    branch_ids: string[];
    active: boolean;
  }>();

  const drivers = useQuery({
    queryKey: deliveryKeys.drivers(list.apiParams),
    queryFn: () => deliveryApi.drivers(list.apiParams),
    placeholderData: keepPreviousData,
  });

  const teamQuery = useQuery({
    queryKey: teamKeys.members(),
    queryFn: () => teamApi.members(),
    enabled: modalOpen && canViewTeam,
    staleTime: 5 * 60_000,
  });

  const openCreate = () => {
    setEditing(null);
    setFormError(null);
    form.setFieldsValue({
      membership_id: undefined,
      name: '',
      phone: '',
      vehicle_number: '',
      branch_ids: branches.data?.[0]?.id ? [branches.data[0].id] : [],
      active: true,
    });
    setModalOpen(true);
  };

  const openEdit = (dr: Driver) => {
    setEditing(dr);
    setFormError(null);
    form.setFieldsValue({
      membership_id: dr.membership_id,
      name: dr.name,
      phone: dr.phone,
      vehicle_number: dr.vehicle_number,
      branch_ids: dr.branches.map((b) => b.id),
      active: dr.active,
    });
    setModalOpen(true);
  };

  const saveMutation = useMutation({
    mutationFn: async () => {
      setFormError(null);
      const vals = await form.validateFields();
      if (editing === null) {
        return deliveryApi.createDriver({
          membership_id: vals.membership_id || null,
          name: vals.name.trim(),
          phone: vals.phone.trim(),
          vehicle_number: vals.vehicle_number.trim(),
          branch_ids: vals.branch_ids,
        });
      }
      return deliveryApi.updateDriver(editing.id, {
        version: editing.version,
        membership_id: vals.membership_id || null,
        name: vals.name.trim(),
        phone: vals.phone.trim(),
        vehicle_number: vals.vehicle_number.trim(),
        active: vals.active,
        branch_ids: vals.branch_ids,
      });
    },
    onSuccess: async () => {
      setModalOpen(false);
      await qc.invalidateQueries({ queryKey: deliveryKeys.all });
      void message.success(editing === null ? 'Driver added.' : 'Driver updated.');
    },
    onError: (err) => {
      const unknown = applyServerFieldErrors(form, err, [
        'membership_id',
        'name',
        'phone',
        'vehicle_number',
        'branch_ids',
      ]);
      setFormError(unknown.length > 0 ? unknown.join(' ') : toApiError(err).message);
    },
  });

  const columns: NxColumn<Driver>[] = [
    {
      key: 'name',
      title: 'Driver',
      sortKey: 'name',
      hideable: false,
      render: (dr) => (
        <Space size={6}>
          <strong>{dr.name}</strong>
          <Tag>{dr.membership_id !== null ? 'Staff' : 'External'}</Tag>
        </Space>
      ),
    },
    { key: 'phone', title: 'Phone', render: (dr) => dr.phone },
    {
      key: 'vehicle',
      title: 'Vehicle',
      render: (dr) => dr.vehicle_number || '—',
    },
    {
      key: 'branches',
      title: 'Branches',
      render: (dr) => dr.branches.map((b) => b.name).join(', '),
    },
    {
      key: 'active',
      title: 'Status',
      render: (dr) => (
        <NxStatusBadge
          label={dr.active ? 'Active' : 'Inactive'}
          tone={dr.active ? 'success' : 'warning'}
        />
      ),
    },
    {
      key: 'edit',
      title: '',
      width: 80,
      render: (dr) => (
        <Can permission="orders.driver.manage">
          <Button
            size="small"
            onClick={() => {
              openEdit(dr);
            }}
          >
            Edit
          </Button>
        </Can>
      ),
    },
  ];

  const branchOptions = (branches.data ?? []).map((b) => ({ value: b.id, label: b.name }));
  const memberOptions = (teamQuery.data ?? [])
    .filter((m) => m.status === 'active')
    .map((m) => ({ value: m.membership_id, label: `${m.user.name} (${m.user.email})` }));

  return (
    <>
      <NxPageHeader
        title="Drivers"
        description="Internal delivery staff and third-party drivers eligible for branch runs."
        actions={
          <Can permission="orders.driver.manage">
            <Button type="primary" icon={<PlusOutlined />} onClick={openCreate}>
              New driver
            </Button>
          </Can>
        }
      />
      <Card>
        <NxDataTable
          tableKey="orders.drivers"
          columns={columns}
          rowKey={(dr) => dr.id}
          list={list}
          page={drivers.data}
          loading={drivers.isFetching}
          error={drivers.error}
          onRetry={() => {
            void drivers.refetch();
          }}
          searchPlaceholder="Search driver name, phone or vehicle"
          filters={
            <>
              <FilterSelect list={list} name="branch_id" label="Branch" options={branchOptions} />
              <Select
                aria-label="Active status"
                allowClear
                placeholder="All drivers"
                style={{ minWidth: 140 }}
                value={list.state.filters.active}
                options={[
                  { value: 'true', label: 'Active' },
                  { value: 'false', label: 'Inactive' },
                ]}
                onChange={(v: string | undefined) => {
                  list.update({ filters: { active: v ?? '' } });
                }}
              />
            </>
          }
          empty={<Empty description="No drivers added yet." />}
        />
      </Card>

      <Modal
        title={editing === null ? 'New driver' : `Edit ${editing.name}`}
        open={modalOpen}
        onCancel={() => {
          setModalOpen(false);
        }}
        onOk={() => {
          saveMutation.mutate();
        }}
        confirmLoading={saveMutation.isPending}
      >
        {formError !== null && (
          <Alert type="error" showIcon title={formError} style={{ marginBottom: 12 }} />
        )}
        <Form form={form} layout="vertical">
          <Form.Item label="Name" name="name" rules={[{ required: true, message: 'Enter name.' }]}>
            <Input />
          </Form.Item>
          <Form.Item
            label="Phone"
            name="phone"
            rules={[{ required: true, message: 'Enter phone number.' }]}
          >
            <Input placeholder="+919820011223" />
          </Form.Item>
          <Form.Item label="Vehicle number" name="vehicle_number">
            <Input placeholder="MH01AB1234" />
          </Form.Item>
          {canViewTeam && (
            <Form.Item
              label="Linked staff member (leave blank for external driver)"
              name="membership_id"
            >
              <Select allowClear options={memberOptions} placeholder="External driver" />
            </Form.Item>
          )}
          <Form.Item
            label="Assigned branches"
            name="branch_ids"
            rules={[{ required: true, message: 'Select at least one branch.' }]}
          >
            <Select mode="multiple" options={branchOptions} />
          </Form.Item>
          {editing !== null && (
            <Form.Item name="active" valuePropName="checked">
              <Checkbox>Active</Checkbox>
            </Form.Item>
          )}
        </Form>
      </Modal>
    </>
  );
}
