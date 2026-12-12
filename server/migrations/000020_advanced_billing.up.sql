-- Advanced billing: draft invoice discard metadata, finalised invoice
-- cancellation workflow (R3), and AR ledger reversal doc types (Phase 7A/B).

ALTER TABLE ledger_entries DROP CONSTRAINT ledger_entries_doc_type_check;
ALTER TABLE ledger_entries ADD CONSTRAINT ledger_entries_doc_type_check
  CHECK (doc_type IN ('invoice', 'payment', 'credit_note', 'refund', 'invoice_reversal', 'payment_reversal'));

ALTER TABLE invoices
  ADD COLUMN discarded_by   uuid REFERENCES users (id),
  ADD COLUMN discarded_at   timestamptz,
  ADD COLUMN discard_reason text NOT NULL DEFAULT '' CHECK (char_length(discard_reason) <= 500);

CREATE TABLE invoice_cancellations (
  id                       uuid        NOT NULL PRIMARY KEY,
  tenant_id                uuid        NOT NULL REFERENCES tenants (id),
  invoice_id               uuid        NOT NULL,
  reason                   text        NOT NULL CHECK (char_length(reason) BETWEEN 1 AND 500),
  status                   text        NOT NULL DEFAULT 'requested'
    CHECK (status IN ('requested', 'review_required', 'approved', 'rejected', 'completed')),
  supply_facts_confirmed   jsonb,
  decision_note            text        NOT NULL DEFAULT '' CHECK (char_length(decision_note) <= 500),
  requested_by             uuid        NOT NULL REFERENCES users (id),
  requested_at             timestamptz NOT NULL DEFAULT now(),
  reviewed_by              uuid        REFERENCES users (id),
  reviewed_at              timestamptz,
  approved_by              uuid        REFERENCES users (id),
  approved_at              timestamptz,
  reversal_ledger_entry_id uuid        REFERENCES ledger_entries (id),
  completed_at             timestamptz,
  updated_at               timestamptz NOT NULL DEFAULT now(),
  version                  integer     NOT NULL DEFAULT 1,
  UNIQUE (tenant_id, id),
  FOREIGN KEY (tenant_id, invoice_id) REFERENCES invoices (tenant_id, id)
);
-- Only one non-rejected cancellation may exist per invoice.
CREATE UNIQUE INDEX invoice_cancellations_active_uq ON invoice_cancellations (tenant_id, invoice_id)
  WHERE status IN ('requested', 'review_required', 'approved', 'completed');
CREATE INDEX invoice_cancellations_list_ix ON invoice_cancellations (tenant_id, status, requested_at DESC);
CREATE TRIGGER invoice_cancellations_updated_at BEFORE UPDATE ON invoice_cancellations FOR EACH ROW EXECUTE FUNCTION set_updated_at();

ALTER TABLE invoice_cancellations ENABLE ROW LEVEL SECURITY;
ALTER TABLE invoice_cancellations FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON invoice_cancellations
  USING (tenant_id = app_current_tenant())
  WITH CHECK (tenant_id = app_current_tenant());

GRANT SELECT, INSERT, UPDATE ON invoice_cancellations TO nexus_app;
