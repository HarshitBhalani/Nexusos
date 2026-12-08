import { Segmented } from 'antd';
import { createPortal } from 'react-dom';
import type { InvoiceDetail } from '@/modules/billing/api/billingApi';
import { useAuthStore } from '@/stores/authStore';
import { formatDateTime } from '@/utils/dates';
import { isZero } from '@/utils/decimal';
import { formatMoney } from '@/utils/money';
import type { Paper } from '../model/paper';

const PAPERS: readonly { value: Paper; label: string }[] = [
  { value: 't58', label: '58 mm' },
  { value: 't80', label: '80 mm' },
  { value: 'a4', label: 'A4' },
];

export function PaperSelect({ value, onChange }: { value: Paper; onChange: (p: Paper) => void }) {
  return (
    <Segmented<Paper>
      aria-label="Paper"
      size="small"
      value={value}
      options={PAPERS.map((p) => ({ value: p.value, label: p.label }))}
      onChange={onChange}
    />
  );
}

const money = (v: string) => formatMoney(v, { currency: false });
const qty = (v: string) => formatMoney(v, { currency: false, minDecimals: 0 });

/** A sale's receipt: the tax invoice (or bill of supply) as printed for the customer. */
export function Receipt({ invoice, paper }: { invoice: InvoiceDetail; paper: Paper }) {
  const tenant = useAuthStore((s) => s.tenant);
  const title = invoice.doc_kind === 'bill_of_supply' ? 'BILL OF SUPPLY' : 'TAX INVOICE';
  const rows: [string, string][] = [];
  if (!isZero(invoice.discount_total)) {
    rows.push(['Discount', money(invoice.discount_total)]);
  }
  rows.push(['Taxable value', money(invoice.subtotal)]);
  if (!isZero(invoice.cgst_total)) {
    rows.push(['CGST', money(invoice.cgst_total)]);
  }
  if (!isZero(invoice.sgst_total)) {
    rows.push(['SGST', money(invoice.sgst_total)]);
  }
  if (!isZero(invoice.igst_total)) {
    rows.push(['IGST', money(invoice.igst_total)]);
  }
  if (!isZero(invoice.cess_total)) {
    rows.push(['Cess', money(invoice.cess_total)]);
  }
  if (!isZero(invoice.round_off)) {
    rows.push(['Round off', money(invoice.round_off)]);
  }
  return (
    <div className="nx-receipt" data-paper={paper} data-testid="receipt">
      <div className="center">
        <strong>{tenant?.name ?? ''}</strong>
        <div>{invoice.branch.name}</div>
        {invoice.supplier_gstin !== null && <div>GSTIN {invoice.supplier_gstin}</div>}
        <div>{title}</div>
      </div>
      <hr />
      <div>No. {invoice.number ?? '—'}</div>
      <div>{formatDateTime(invoice.finalised_at ?? invoice.created_at)}</div>
      {invoice.customer_name !== '' && <div>To: {invoice.customer_name}</div>}
      {invoice.customer_gstin !== null && <div>GSTIN {invoice.customer_gstin}</div>}
      <hr />
      <table>
        <thead>
          <tr>
            <th>Item</th>
            <th className="num">Qty</th>
            <th className="num">Amount</th>
          </tr>
        </thead>
        <tbody>
          {invoice.lines.map((l) => (
            <tr key={l.position}>
              <td>
                {l.name}
                <br />
                <span>
                  @ {money(l.unit_price)}
                  {isZero(l.discount) ? '' : ` − ${money(l.discount)}`}
                  {invoice.doc_kind === 'bill_of_supply' ? '' : ` · GST ${qty(l.tax_rate)}%`}
                </span>
              </td>
              <td className="num">
                {qty(l.qty)} {l.unit.code}
              </td>
              <td className="num">{money(l.line_total)}</td>
            </tr>
          ))}
        </tbody>
      </table>
      <hr />
      <table>
        <tbody>
          {rows.map(([label, value]) => (
            <tr key={label}>
              <td>{label}</td>
              <td className="num">{value}</td>
            </tr>
          ))}
          <tr>
            <td>
              <strong>TOTAL</strong>
            </td>
            <td className="num">
              <strong>{formatMoney(invoice.grand_total)}</strong>
            </td>
          </tr>
        </tbody>
      </table>
      <hr />
      <table>
        <tbody>
          {invoice.payments.map((p) => (
            <tr key={p.payment_id}>
              <td>
                {p.payment_mode.name}
                {p.tendered !== null &&
                  ` (given ${money(p.tendered)}, change ${money(p.change ?? '0')})`}
              </td>
              <td className="num">{money(p.amount)}</td>
            </tr>
          ))}
          {!isZero(invoice.amount_due) && (
            <tr>
              <td>On account</td>
              <td className="num">{money(invoice.amount_due)}</td>
            </tr>
          )}
        </tbody>
      </table>
      {invoice.declaration !== '' && (
        <>
          <hr />
          <div>{invoice.declaration}</div>
        </>
      )}
      <hr />
      <div className="center">Thank you!</div>
    </div>
  );
}

/** Renders the receipt outside the app so print CSS can show only it. */
export function PrintArea({ invoice, paper }: { invoice: InvoiceDetail; paper: Paper }) {
  return createPortal(
    <div className="nx-print-root">
      <Receipt invoice={invoice} paper={paper} />
    </div>,
    document.body,
  );
}
