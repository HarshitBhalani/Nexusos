-- Quotations (Phase 6B, doc 05 §5): bulk quotes with lifecycle
-- (draft → sent → approved/rejected/expired → converted), price snapshots
-- (R4), hard delete for drafts only (A19), and scheduled expiry.

CREATE TABLE quotations (
  id                    uuid          NOT NULL PRIMARY KEY,
  tenant_id             uuid          NOT NULL REFERENCES tenants (id),
  number                text          CHECK (char_length(number) <= 16),
  branch_id             uuid          NOT NULL,
  business_entity_id    uuid          NOT NULL,
  customer_id           uuid,
  customer_name         text          NOT NULL DEFAULT '' CHECK (char_length(customer_name) <= 200),
  customer_phone        text          CHECK (customer_phone ~ '^\+?[0-9]{7,15}$'),
  ship_to               jsonb,
  -- Business date of the quote in the branch's timezone; also the pricing date (R4).
  quotation_date        date          NOT NULL,
  valid_until           date          NOT NULL CHECK (valid_until >= quotation_date),
  -- End of valid_until in the branch's timezone; used by expire_quotations.
  expires_at            timestamptz   NOT NULL,
  status                text          NOT NULL DEFAULT 'draft'
    CHECK (status IN ('draft', 'sent', 'approved', 'rejected', 'expired', 'converted')),
  doc_kind              text          NOT NULL CHECK (doc_kind IN ('tax_invoice', 'bill_of_supply')),
  place_of_supply_state text          NOT NULL CHECK (place_of_supply_state ~ '^[0-9]{2}$'),
  inter_state           boolean       NOT NULL,
  pricing_tax_mode      text          NOT NULL CHECK (pricing_tax_mode IN ('inclusive', 'exclusive')),
  tax_rule_version      text          NOT NULL,
  discount_total        numeric(18,4) NOT NULL DEFAULT 0 CHECK (discount_total >= 0),
  subtotal              numeric(18,4) NOT NULL,
  cgst_total            numeric(18,4) NOT NULL,
  sgst_total            numeric(18,4) NOT NULL,
  igst_total            numeric(18,4) NOT NULL,
  cess_total            numeric(18,4) NOT NULL,
  tax_total             numeric(18,4) NOT NULL,
  round_off             numeric(18,4) NOT NULL,
  grand_total           numeric(18,4) NOT NULL CHECK (grand_total >= 0),
  notes                 text          NOT NULL DEFAULT '' CHECK (char_length(notes) <= 2000),
  created_by            uuid          NOT NULL REFERENCES users (id),
  created_at            timestamptz   NOT NULL DEFAULT now(),
  updated_at            timestamptz   NOT NULL DEFAULT now(),
  sent_by               uuid          REFERENCES users (id),
  sent_at               timestamptz,
  decided_by            uuid          REFERENCES users (id),
  decided_at            timestamptz,
  decision_note         text          NOT NULL DEFAULT '' CHECK (char_length(decision_note) <= 500),
  converted_order_id    uuid,
  converted_by          uuid          REFERENCES users (id),
  converted_at          timestamptz,
  version               integer       NOT NULL DEFAULT 1,
  UNIQUE (tenant_id, id),
  FOREIGN KEY (tenant_id, branch_id)          REFERENCES branches (tenant_id, id),
  FOREIGN KEY (tenant_id, customer_id)        REFERENCES customers (tenant_id, id),
  FOREIGN KEY (tenant_id, converted_order_id) REFERENCES orders (tenant_id, id),
  CHECK ((status = 'draft') = (number IS NULL)),
  CHECK ((status = 'converted') = (converted_order_id IS NOT NULL)),
  CHECK (status <> 'rejected' OR decision_note <> '')
);
CREATE UNIQUE INDEX quotations_number_uq ON quotations (tenant_id, business_entity_id, number) WHERE number IS NOT NULL;
CREATE UNIQUE INDEX quotations_order_uq ON quotations (tenant_id, converted_order_id) WHERE converted_order_id IS NOT NULL;
CREATE INDEX quotations_list_ix ON quotations (tenant_id, branch_id, status, valid_until);
CREATE INDEX quotations_customer_ix ON quotations (tenant_id, customer_id, created_at DESC);
CREATE INDEX quotations_expiry_ix ON quotations (expires_at) WHERE status IN ('sent', 'approved');
CREATE TRIGGER quotations_updated_at BEFORE UPDATE ON quotations FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- Only unused drafts may be deleted (A19).
CREATE FUNCTION quotations_delete_guard() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF OLD.status <> 'draft' THEN
    RAISE EXCEPTION 'only draft quotations can be deleted' USING ERRCODE = 'check_violation';
  END IF;
  RETURN OLD;
END
$$;
CREATE TRIGGER quotations_delete_guard BEFORE DELETE ON quotations FOR EACH ROW EXECUTE FUNCTION quotations_delete_guard();

ALTER TABLE orders ADD COLUMN quotation_id uuid;
ALTER TABLE orders ADD FOREIGN KEY (tenant_id, quotation_id) REFERENCES quotations (tenant_id, id);
CREATE UNIQUE INDEX orders_quotation_uq ON orders (tenant_id, quotation_id) WHERE quotation_id IS NOT NULL;

CREATE TABLE quotation_items (
  id                  uuid          NOT NULL PRIMARY KEY,
  tenant_id           uuid          NOT NULL REFERENCES tenants (id),
  quotation_id        uuid          NOT NULL,
  position            smallint      NOT NULL CHECK (position >= 0),
  variant_id          uuid          NOT NULL,
  sku                 text          NOT NULL,
  name                text          NOT NULL,
  hsn_code            text,
  unit_id             uuid          NOT NULL,
  unit_code           text          NOT NULL,
  qty                 numeric(18,4) NOT NULL CHECK (qty > 0),
  unit_price          numeric(18,4) NOT NULL CHECK (unit_price >= 0),
  standard_price      numeric(18,4) NOT NULL CHECK (standard_price >= 0),
  price_source        text          NOT NULL,
  price_source_ref_id uuid,
  price_overridden    boolean       NOT NULL DEFAULT false,
  discount_percent    numeric(9,4)  CHECK (discount_percent > 0 AND discount_percent <= 100),
  discount            numeric(18,4) NOT NULL DEFAULT 0 CHECK (discount >= 0),
  pricing_context     jsonb         NOT NULL,
  tax_class_id        uuid,
  tax_rate            numeric(9,4)  NOT NULL,
  cess_rate           numeric(9,4)  NOT NULL,
  taxable_value       numeric(18,4) NOT NULL,
  cgst                numeric(18,4) NOT NULL,
  sgst                numeric(18,4) NOT NULL,
  igst                numeric(18,4) NOT NULL,
  cess                numeric(18,4) NOT NULL,
  tax_total           numeric(18,4) NOT NULL,
  line_total          numeric(18,4) NOT NULL,
  FOREIGN KEY (tenant_id, quotation_id) REFERENCES quotations (tenant_id, id) ON DELETE CASCADE,
  FOREIGN KEY (tenant_id, variant_id)   REFERENCES product_variants (tenant_id, id)
);
ALTER TABLE quotation_items ADD CONSTRAINT quotation_items_position_uq UNIQUE (quotation_id, position) DEFERRABLE INITIALLY DEFERRED;
CREATE INDEX quotation_items_quotation_ix ON quotation_items (tenant_id, quotation_id);

CREATE TABLE quotation_status_history (
  id           uuid        NOT NULL PRIMARY KEY,
  tenant_id    uuid        NOT NULL REFERENCES tenants (id),
  quotation_id uuid        NOT NULL,
  from_status  text,
  to_status    text        NOT NULL,
  actor_id     uuid        REFERENCES users (id),
  reason       text        NOT NULL DEFAULT '' CHECK (char_length(reason) <= 500),
  at           timestamptz NOT NULL DEFAULT now(),
  FOREIGN KEY (tenant_id, quotation_id) REFERENCES quotations (tenant_id, id) ON DELETE CASCADE
);
CREATE INDEX quotation_status_history_ix ON quotation_status_history (tenant_id, quotation_id, at);

-- Marks sent/approved quotations past their validity date as expired across
-- tenants. Called by the worker as nexus_platform using SKIP LOCKED and
-- explicit platform RLS policies (FORCE RLS would block a definer function).
CREATE FUNCTION expire_quotations(p_limit integer) RETURNS integer
  LANGUAGE plpgsql SET search_path = public
  AS $$
DECLARE
  r    record;
  done integer := 0;
BEGIN
  IF p_limit < 1 OR p_limit > 10000 THEN
    RAISE EXCEPTION 'p_limit must be between 1 and 10000';
  END IF;
  FOR r IN
    SELECT id, tenant_id, number, status, valid_until, expires_at
    FROM quotations
    WHERE status IN ('sent', 'approved') AND expires_at <= now()
    ORDER BY tenant_id, id
    LIMIT p_limit
    FOR UPDATE SKIP LOCKED
  LOOP
    UPDATE quotations SET status = 'expired', version = version + 1 WHERE id = r.id;
    INSERT INTO quotation_status_history (id, tenant_id, quotation_id, from_status, to_status, reason)
    VALUES (gen_random_uuid(), r.tenant_id, r.id, r.status, 'expired', 'Validity date elapsed.');
    INSERT INTO audit_logs (id, tenant_id, actor_type, action, entity_type, entity_id, before, after)
    VALUES (gen_random_uuid(), r.tenant_id, 'system', 'quotation.expired', 'quotation', r.id,
            jsonb_build_object('status', r.status, 'number', r.number),
            jsonb_build_object('status', 'expired', 'valid_until', r.valid_until, 'expires_at', r.expires_at));
    done := done + 1;
  END LOOP;
  RETURN done;
END
$$;
REVOKE ALL ON FUNCTION expire_quotations(integer) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION expire_quotations(integer) TO nexus_platform;

-- ─────────────────────────────── Isolation and grants ───────────────────────────────

DO $$
DECLARE t text;
BEGIN
  FOREACH t IN ARRAY ARRAY['quotations', 'quotation_items', 'quotation_status_history']
  LOOP
    EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
    EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
    EXECUTE format('CREATE POLICY tenant_isolation ON %I USING (tenant_id = app_current_tenant()) '
                   'WITH CHECK (tenant_id = app_current_tenant())', t);
  END LOOP;
END
$$;

CREATE POLICY platform_quotation_expiry ON quotations TO nexus_platform USING (true) WITH CHECK (true);
CREATE POLICY platform_quotation_expiry ON quotation_status_history TO nexus_platform USING (true) WITH CHECK (true);
GRANT SELECT, UPDATE ON quotations TO nexus_platform;
GRANT INSERT ON quotation_status_history TO nexus_platform;

GRANT SELECT, INSERT, UPDATE, DELETE ON quotations, quotation_items TO nexus_app;
GRANT SELECT, INSERT, DELETE ON quotation_status_history TO nexus_app;
