import { PrinterOutlined, WarningOutlined } from '@ant-design/icons';
import { keepPreviousData, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  Alert,
  App,
  Button,
  Card,
  Col,
  Descriptions,
  Empty,
  Flex,
  Input,
  Modal,
  Row,
  Skeleton,
  Typography,
  type InputRef,
} from 'antd';
import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { Link } from 'react-router';
import { NxPageHeader } from '@/components/common/NxPageHeader';
import { ApiErrorState } from '@/components/feedback/ApiErrorState';
import { describeFormError } from '@/components/forms/formErrors';
import { useMyBranches } from '@/hooks/useMyBranches';
import { usePermission, usePermissionIn } from '@/hooks/usePermission';
import { useWorkspacePath } from '@/hooks/useWorkspaceParams';
import {
  BILLING_PERM,
  billingApi,
  billingKeys,
  type CheckoutInput,
  type InvoiceDetail,
  type QuoteInput,
} from '@/modules/billing/api/billingApi';
import { BranchSelect } from '@/modules/inventory/components/BranchSelect';
import { toApiError, type ApiError } from '@/services/api';
import { useAuthStore } from '@/stores/authStore';
import { isZero } from '@/utils/decimal';
import { formatMoney } from '@/utils/money';
import { CartTable } from '../components/CartTable';
import { CustomerPicker, type ChosenCustomer } from '../components/CustomerPicker';
import { PaymentModal, type PaymentResult } from '../components/PaymentModal';
import { ProductSearch } from '../components/ProductSearch';
import { PaperSelect, PrintArea, Receipt } from '../components/Receipt';
import { usePaper } from '../model/paper';
import { CloseTillModal, OpenTill } from '../components/TillSession';
import {
  addItem,
  removeLine,
  toSaleLines,
  updateLine,
  type CartItem,
  type CartLine,
} from '../model/cart';
import {
  isRetryable,
  loadPending,
  removePending,
  savePending,
  type PendingSale,
} from '../model/pendingSales';

const BRANCH_KEY = 'nx.pos.branch';
const newKey = () => crypto.randomUUID();
const str = (v: unknown): string => (typeof v === 'string' ? v : '');

/** Remembers the till's branch on this device; defaults to the first branch you can sell in. */
function useTillBranch(): [string | undefined, (id: string) => void] {
  const branches = useMyBranches();
  const canIn = usePermissionIn();
  const [chosen, setChosen] = useState<string | null>(() => localStorage.getItem(BRANCH_KEY));
  const sellable = (branches.data ?? []).filter((b) => canIn(BILLING_PERM.sell, b.id));
  const branchId = sellable.some((b) => b.id === chosen) ? (chosen ?? undefined) : sellable[0]?.id;
  return [
    branchId,
    (id) => {
      localStorage.setItem(BRANCH_KEY, id);
      setChosen(id);
    },
  ];
}

/** Debounces a value (the cart, before asking for a quote). */
function useDebounced<T>(value: T, ms: number): T {
  const [v, setV] = useState(value);
  useEffect(() => {
    const t = setTimeout(() => {
      setV(value);
    }, ms);
    return () => {
      clearTimeout(t);
    };
  }, [value, ms]);
  return v;
}

interface Shortage {
  sku: string;
  name: string;
  on_hand: string;
  requested: string;
}

function shortages(e: ApiError): Shortage[] {
  const lines = e.details?.lines;
  return Array.isArray(lines) ? (lines as Shortage[]) : [];
}

function ShortageList({ lines }: { lines: readonly Shortage[] }) {
  return (
    <ul style={{ margin: '4px 0 0', paddingLeft: 18 }}>
      {lines.map((l) => (
        <li key={l.sku}>
          {l.name} ({l.sku}): {formatMoney(l.on_hand, { currency: false, minDecimals: 0 })} in
          stock, selling {formatMoney(l.requested, { currency: false, minDecimals: 0 })}
        </li>
      ))}
    </ul>
  );
}

/** Sales saved on this device while the server couldn't be reached; resent automatically. */
function usePendingSales(tenantId: string | undefined) {
  const queryClient = useQueryClient();
  const [pending, setPending] = useState<PendingSale[]>(() =>
    tenantId === undefined ? [] : loadPending(tenantId),
  );
  const [sending, setSending] = useState(false);
  const refresh = useCallback(() => {
    setPending(tenantId === undefined ? [] : loadPending(tenantId));
  }, [tenantId]);

  const resend = useCallback(async () => {
    if (tenantId === undefined || sending) {
      return;
    }
    setSending(true);
    for (const sale of loadPending(tenantId)) {
      try {
        await billingApi.checkout(sale.input, sale.key);
        removePending(tenantId, sale.key);
      } catch (error) {
        const e = toApiError(error);
        if (isRetryable(e)) {
          break;
        }
        savePending(tenantId, { ...sale, error: describeFormError(e) });
      }
    }
    setSending(false);
    refresh();
    void queryClient.invalidateQueries({ queryKey: billingKeys.all });
  }, [tenantId, sending, refresh, queryClient]);

  useEffect(() => {
    const onOnline = () => {
      void resend();
    };
    window.addEventListener('online', onOnline);
    return () => {
      window.removeEventListener('online', onOnline);
    };
  }, [resend]);

  return { pending, sending, resend, refresh };
}

function PendingBanner({
  pending,
  sending,
  onResend,
  onDiscard,
}: {
  pending: readonly PendingSale[];
  sending: boolean;
  onResend: () => void;
  onDiscard: (key: string) => void;
}) {
  if (pending.length === 0) {
    return null;
  }
  const failed = pending.filter((p) => p.error !== null);
  return (
    <Alert
      type={failed.length > 0 ? 'error' : 'warning'}
      showIcon
      icon={<WarningOutlined />}
      style={{ marginBottom: 12 }}
      title={`${String(pending.length)} sale${pending.length === 1 ? '' : 's'} not yet sent to the server`}
      description={
        <Flex vertical gap={4}>
          <span>
            They are saved on this device and are sent again when the connection is back. Don't ring
            them up a second time.
          </span>
          {failed.map((p) => (
            <Flex key={p.key} gap={8} align="center" wrap>
              <span>
                {formatMoney(p.total)}: {p.error}
              </span>
              <Button
                size="small"
                danger
                onClick={() => {
                  onDiscard(p.key);
                }}
              >
                Discard
              </Button>
            </Flex>
          ))}
        </Flex>
      }
      action={
        <Button size="small" loading={sending} onClick={onResend}>
          Send now
        </Button>
      }
    />
  );
}

function SaleDone({ invoice, onNext }: { invoice: InvoiceDetail; onNext: () => void }) {
  const [paper, setPaper] = usePaper();
  const change = invoice.payments.reduce<string | null>((c, p) => p.change ?? c, null);
  return (
    <Modal
      open
      title={`Sale ${invoice.number ?? ''} complete`}
      width={paper === 'a4' ? 760 : 420}
      onCancel={onNext}
      footer={
        <Flex justify="space-between" align="center">
          <PaperSelect value={paper} onChange={setPaper} />
          <Flex gap={8}>
            <Button
              icon={<PrinterOutlined />}
              onClick={() => {
                window.print();
              }}
            >
              Print
            </Button>
            <Button type="primary" onClick={onNext} autoFocus>
              New sale
            </Button>
          </Flex>
        </Flex>
      }
    >
      {change !== null && !isZero(change) && (
        <Alert
          type="success"
          showIcon
          style={{ marginBottom: 12 }}
          title={`Give change: ${formatMoney(change)}`}
        />
      )}
      <div style={{ maxHeight: 420, overflow: 'auto', border: '1px solid #eee', padding: 8 }}>
        <Receipt invoice={invoice} paper={paper} />
      </div>
      <PrintArea invoice={invoice} paper={paper} />
    </Modal>
  );
}

function Till({ branchId, branchName }: { branchId: string; branchName: string }) {
  const { modal, message } = App.useApp();
  const queryClient = useQueryClient();
  const tenantId = useAuthStore((s) => s.tenant?.id);
  const can = usePermissionIn();
  const canSeeCustomers = usePermission('customers.customer.view');
  const searchRef = useRef<InputRef>(null);
  const [cart, setCart] = useState<CartLine[]>([]);
  const [customer, setCustomer] = useState<ChosenCustomer | null>(null);
  const [walkIn, setWalkIn] = useState({ name: '', phone: '' });
  const [paying, setPaying] = useState(false);
  const [closing, setClosing] = useState(false);
  const [done, setDone] = useState<InvoiceDetail | null>(null);
  const [payError, setPayError] = useState<ReactNode>(null);
  const keyRef = useRef(newKey());
  const pendingSales = usePendingSales(tenantId);

  const session = useQuery({
    queryKey: billingKeys.currentSession(branchId),
    queryFn: () => billingApi.currentSession(branchId),
  });
  const modes = useQuery({
    queryKey: billingKeys.paymentModes,
    queryFn: billingApi.paymentModes,
    staleTime: 5 * 60_000,
  });

  const lines = useMemo(() => toSaleLines(cart), [cart]);
  const currentInput: QuoteInput = useMemo(
    () => ({ branch_id: branchId, customer_id: customer?.id ?? null, lines }),
    [branchId, customer, lines],
  );
  const quoteInput = useDebounced(currentInput, 250);
  const quote = useQuery({
    queryKey: billingKeys.quote(quoteInput),
    queryFn: () => billingApi.quote(quoteInput),
    enabled: quoteInput.lines.length > 0,
    placeholderData: keepPreviousData,
  });
  // Pay only for the total of the cart as it is now.
  const quoteFresh = quote.isSuccess && !quote.isPlaceholderData && quoteInput === currentInput;
  const cartValid = cart.length > 0 && lines.length === cart.length;

  const resetSale = useCallback(() => {
    setCart([]);
    setCustomer(null);
    setWalkIn({ name: '', phone: '' });
    setPayError(null);
    keyRef.current = newKey();
    setTimeout(() => searchRef.current?.focus(), 0);
  }, []);

  const checkout = useMutation({
    mutationFn: ({ input, key }: { input: CheckoutInput; key: string }) =>
      billingApi.checkout(input, key),
  });

  const submit = (
    result: PaymentResult,
    flags: { allowNegative?: boolean; overrideCredit?: boolean } = {},
  ) => {
    if (quote.data === undefined || tenantId === undefined) {
      return;
    }
    const input: CheckoutInput = {
      ...quoteInput,
      customer_name: customer === null ? walkIn.name.trim() : undefined,
      customer_phone:
        customer === null && walkIn.phone.trim() !== '' ? walkIn.phone.trim() : undefined,
      payments: result.payments,
      expected_total: quote.data.grand_total,
      notes: result.notes,
      send_to_counter: result.sendToCounter,
      allow_negative_stock: flags.allowNegative === true ? true : undefined,
      override_credit_limit: flags.overrideCredit === true ? true : undefined,
    };
    // A confirmed retry changes the request, so it gets a new key.
    if (flags.allowNegative === true || flags.overrideCredit === true) {
      keyRef.current = newKey();
    }
    const key = keyRef.current;
    const total = quote.data.grand_total;
    setPayError(null);
    savePending(tenantId, { key, input, total, createdAt: new Date().toISOString(), error: null });
    checkout.mutate(
      { input, key },
      {
        onSuccess: (invoice) => {
          removePending(tenantId, key);
          pendingSales.refresh();
          setPaying(false);
          setDone(invoice);
          void queryClient.invalidateQueries({ queryKey: billingKeys.currentSession(branchId) });
          void queryClient.invalidateQueries({ queryKey: ['inventory'] });
        },
        onError: (error) => {
          const e = toApiError(error);
          if (isRetryable(e)) {
            // Kept on this device and resent with the same key: it can't be recorded twice.
            pendingSales.refresh();
            setPaying(false);
            void message.warning(
              'No connection. The sale is saved on this device and will be sent automatically.',
            );
            resetSale();
            return;
          }
          removePending(tenantId, key);
          pendingSales.refresh();
          switch (e.code) {
            case 'PRICE_CHANGED':
              void quote.refetch();
              setPayError(
                <Alert
                  type="warning"
                  showIcon
                  title="Prices changed while you were taking payment"
                  description="The cart now shows the new total. Check it with the customer and take payment again."
                />,
              );
              setPaying(false);
              return;
            case 'NEGATIVE_STOCK_WARNING':
              modal.confirm({
                title: 'Some items are out of stock here',
                content: <ShortageList lines={shortages(e)} />,
                okText: 'Sell anyway',
                onOk: () => {
                  submit(result, { ...flags, allowNegative: true });
                },
              });
              return;
            case 'CREDIT_LIMIT_EXCEEDED': {
              const d = e.details ?? {};
              const text = `Limit ${formatMoney(str(d.credit_limit))}, outstanding ${formatMoney(str(d.outstanding))}, this sale adds ${formatMoney(str(d.requested))}.`;
              if (can(BILLING_PERM.creditOverride, branchId)) {
                modal.confirm({
                  title: e.message,
                  content: `${text} You can allow it; the override is recorded.`,
                  okText: 'Allow this once',
                  okButtonProps: { danger: true },
                  onOk: () => {
                    submit(result, { ...flags, overrideCredit: true });
                  },
                });
              } else {
                setPayError(
                  <Alert
                    type="error"
                    showIcon
                    title={e.message}
                    description={`${text} Take more now, or ask a manager.`}
                  />,
                );
              }
              return;
            }
            case 'INSUFFICIENT_STOCK':
              setPayError(
                <Alert
                  type="error"
                  showIcon
                  title={e.message}
                  description={<ShortageList lines={shortages(e)} />}
                />,
              );
              return;
            case 'POS_SESSION_REQUIRED':
              setPaying(false);
              void queryClient.invalidateQueries({
                queryKey: billingKeys.currentSession(branchId),
              });
              void message.error(e.message);
              return;
            default:
              setPayError(<Alert type="error" showIcon title={describeFormError(e)} />);
          }
        },
      },
    );
  };

  // F2 = search, F9 = pay.
  const canPay = cartValid && quoteFresh && !paying && done === null;
  useEffect(() => {
    const onKey = (ev: KeyboardEvent) => {
      if (ev.key === 'F2') {
        ev.preventDefault();
        searchRef.current?.focus();
      } else if (ev.key === 'F9' && canPay) {
        ev.preventDefault();
        setPaying(true);
      }
    };
    window.addEventListener('keydown', onKey);
    return () => {
      window.removeEventListener('keydown', onKey);
    };
  }, [canPay]);

  if (session.isPending) {
    return <Skeleton active />;
  }
  if (session.isError) {
    return <ApiErrorState error={session.error} onRetry={() => void session.refetch()} />;
  }
  if (session.data === null) {
    return <OpenTill branchId={branchId} branchName={branchName} />;
  }

  const q = quote.data;
  const add = (item: CartItem) => {
    setCart((c) => addItem(c, item));
  };
  return (
    <>
      <PendingBanner
        pending={pendingSales.pending}
        sending={pendingSales.sending}
        onResend={() => {
          void pendingSales.resend();
        }}
        onDiscard={(key) => {
          if (tenantId !== undefined) {
            removePending(tenantId, key);
            pendingSales.refresh();
          }
        }}
      />
      <Row gutter={16}>
        <Col xs={24} lg={13}>
          <Card>
            <ProductSearch ref={searchRef} onAdd={add} />
          </Card>
        </Col>
        <Col xs={24} lg={11}>
          <Card
            title="Current sale"
            extra={
              <Flex gap={8}>
                <Typography.Text type="secondary">
                  Till: {formatMoney(session.data.summary.sales_total)} in{' '}
                  {String(session.data.summary.sales_count)} sales
                </Typography.Text>
                <Button
                  size="small"
                  onClick={() => {
                    setClosing(true);
                  }}
                >
                  Close till
                </Button>
              </Flex>
            }
          >
            <Flex vertical gap={12}>
              {canSeeCustomers && <CustomerPicker value={customer} onChange={setCustomer} />}
              {customer === null && (
                <Flex gap={8}>
                  <Input
                    aria-label="Customer name"
                    placeholder="Name on the bill (optional)"
                    maxLength={200}
                    value={walkIn.name}
                    onChange={(e) => {
                      setWalkIn((w) => ({ ...w, name: e.target.value }));
                    }}
                  />
                  <Input
                    aria-label="Customer phone"
                    placeholder="Phone (optional)"
                    maxLength={20}
                    value={walkIn.phone}
                    onChange={(e) => {
                      setWalkIn((w) => ({ ...w, phone: e.target.value }));
                    }}
                  />
                </Flex>
              )}
              <CartTable
                cart={cart}
                quote={q}
                canDiscount={can(BILLING_PERM.discount, branchId)}
                canOverride={can(BILLING_PERM.priceOverride, branchId)}
                onChange={(variantId, patch) => {
                  setCart((c) => updateLine(c, variantId, patch));
                }}
                onRemove={(variantId) => {
                  setCart((c) => removeLine(c, variantId));
                }}
              />
              {quote.isError && (
                <Alert type="error" showIcon title={describeFormError(quote.error)} />
              )}
              {q !== undefined && cart.length > 0 && (
                <Descriptions column={1} size="small">
                  {!isZero(q.discount_total) && (
                    <Descriptions.Item label="Discount">
                      −{formatMoney(q.discount_total)}
                    </Descriptions.Item>
                  )}
                  <Descriptions.Item label="Taxable value">
                    {formatMoney(q.subtotal)}
                  </Descriptions.Item>
                  <Descriptions.Item
                    label={q.doc_kind === 'bill_of_supply' ? 'Tax (bill of supply)' : 'GST'}
                  >
                    {formatMoney(q.tax_total)}
                  </Descriptions.Item>
                  {!isZero(q.round_off) && (
                    <Descriptions.Item label="Round off">
                      {formatMoney(q.round_off)}
                    </Descriptions.Item>
                  )}
                  <Descriptions.Item label="Total">
                    <Typography.Title level={3} style={{ margin: 0 }} aria-label="Sale total">
                      {formatMoney(q.grand_total)}
                    </Typography.Title>
                  </Descriptions.Item>
                </Descriptions>
              )}
              <Flex gap={8}>
                <Button
                  disabled={cart.length === 0}
                  onClick={() => {
                    modal.confirm({
                      title: 'Clear this sale?',
                      okText: 'Clear',
                      okButtonProps: { danger: true },
                      onOk: resetSale,
                    });
                  }}
                >
                  Clear
                </Button>
                <Button
                  type="primary"
                  size="large"
                  block
                  disabled={!canPay}
                  loading={quote.isFetching && cart.length > 0}
                  onClick={() => {
                    setPaying(true);
                  }}
                >
                  Pay {q !== undefined && cart.length > 0 ? formatMoney(q.grand_total) : ''} (F9)
                </Button>
              </Flex>
            </Flex>
          </Card>
        </Col>
      </Row>
      {paying && q !== undefined && (
        <PaymentModal
          total={q.grand_total}
          modes={modes.data ?? []}
          customerName={customer?.approved === true ? customer.name : null}
          submitting={checkout.isPending}
          error={payError}
          onSubmit={(r) => {
            submit(r);
          }}
          onClose={() => {
            setPaying(false);
            setPayError(null);
          }}
        />
      )}
      {!paying && payError !== null && <div style={{ marginTop: 12 }}>{payError}</div>}
      {done !== null && (
        <SaleDone
          invoice={done}
          onNext={() => {
            setDone(null);
            resetSale();
          }}
        />
      )}
      {closing && (
        <CloseTillModal
          session={session.data}
          onClose={() => {
            setClosing(false);
          }}
        />
      )}
    </>
  );
}

export function PosPage() {
  const branches = useMyBranches();
  const [branchId, setBranchId] = useTillBranch();
  const to = useWorkspacePath();
  const branch = branches.data?.find((b) => b.id === branchId);
  return (
    <>
      <NxPageHeader
        title="Till"
        actions={
          <Flex gap={8} align="center">
            <Link to={to('pos/sales')}>My sales</Link>
            <Link to={to('pos/counter')}>Counter board</Link>
            <BranchSelect value={branchId} onChange={setBranchId} width={220} />
          </Flex>
        }
      />
      {branches.isPending ? (
        <Skeleton active />
      ) : branchId === undefined || branch === undefined ? (
        <Empty description="You can't sell in any branch. Ask an administrator for the cashier role." />
      ) : (
        <Till key={branchId} branchId={branchId} branchName={branch.name} />
      )}
    </>
  );
}
