-- Phase 9C: print templates, immutable config versions, defaults and seeding.

CREATE TABLE print_templates (
  id              uuid        NOT NULL PRIMARY KEY,
  tenant_id       uuid        NOT NULL REFERENCES tenants (id),
  doc_type        text        NOT NULL CHECK (doc_type IN ('invoice', 'pos_receipt', 'order', 'quotation', 'payment', 'credit_note', 'statement')),
  paper           text        NOT NULL CHECK (paper IN ('a4p', 'a4l', 't58', 't80')),
  name            text        NOT NULL CHECK (char_length(name) BETWEEN 1 AND 120),
  is_default      boolean     NOT NULL DEFAULT false,
  current_version integer     NOT NULL DEFAULT 1 CHECK (current_version >= 1),
  created_by      uuid        REFERENCES users (id),
  created_at      timestamptz NOT NULL DEFAULT now(),
  updated_at      timestamptz NOT NULL DEFAULT now(),
  version         integer     NOT NULL DEFAULT 1,
  UNIQUE (tenant_id, id)
);

CREATE UNIQUE INDEX print_templates_name_uq
  ON print_templates (tenant_id, doc_type, lower(name));
CREATE UNIQUE INDEX print_templates_default_uq
  ON print_templates (tenant_id, doc_type)
  WHERE is_default;
CREATE TRIGGER print_templates_updated_at
  BEFORE UPDATE ON print_templates
  FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE print_template_versions (
  id          uuid        NOT NULL PRIMARY KEY,
  tenant_id   uuid        NOT NULL REFERENCES tenants (id),
  template_id uuid        NOT NULL,
  version     integer     NOT NULL CHECK (version >= 1),
  config      jsonb       NOT NULL CHECK (jsonb_typeof(config) = 'object'),
  created_by  uuid        REFERENCES users (id),
  created_at  timestamptz NOT NULL DEFAULT now(),
  UNIQUE (tenant_id, template_id, version),
  FOREIGN KEY (tenant_id, template_id) REFERENCES print_templates (tenant_id, id) ON DELETE CASCADE
);

CREATE FUNCTION seed_print_templates(p_tenant uuid) RETURNS void LANGUAGE plpgsql AS $$
DECLARE
  v_tpl uuid;
  rec   record;
BEGIN
  FOR rec IN
    SELECT * FROM (VALUES
      ('invoice',     'a4p', 'Standard A4 Tax Invoice', true,  '{"header_title":"TAX INVOICE","show_logo":true,"show_gstin":true,"show_hsn":true,"show_tax_breakup":true,"show_qr":false,"footer_text":"Thank you for your business."}'::jsonb),
      ('pos_receipt', 't80', '80mm Thermal Receipt',    true,  '{"header_title":"RETAIL RECEIPT","show_logo":false,"show_gstin":true,"show_hsn":false,"show_tax_breakup":true,"show_qr":false,"footer_text":"Visit again!"}'::jsonb),
      ('pos_receipt', 't58', '58mm Compact Receipt',    false, '{"header_title":"RECEIPT","show_logo":false,"show_gstin":true,"show_hsn":false,"show_tax_breakup":false,"show_qr":false,"footer_text":"Thank you!"}'::jsonb),
      ('order',       'a4p', 'Bulk Sales Order',        true,  '{"header_title":"SALES ORDER","show_logo":true,"show_gstin":true,"show_hsn":true,"show_tax_breakup":true,"show_qr":false,"footer_text":"Subject to stock confirmation."}'::jsonb),
      ('quotation',   'a4p', 'Sales Quotation',         true,  '{"header_title":"QUOTATION","show_logo":true,"show_gstin":true,"show_hsn":true,"show_tax_breakup":true,"show_qr":false,"footer_text":"Valid until expiry date listed above."}'::jsonb),
      ('payment',     'a4p', 'Payment Receipt',         true,  '{"header_title":"PAYMENT RECEIPT","show_logo":true,"show_gstin":true,"show_hsn":false,"show_tax_breakup":false,"show_qr":false,"footer_text":"Received with thanks."}'::jsonb),
      ('credit_note', 'a4p', 'Credit Note',             true,  '{"header_title":"CREDIT NOTE","show_logo":true,"show_gstin":true,"show_hsn":true,"show_tax_breakup":true,"show_qr":false,"footer_text":"Issued under GST credit note rules."}'::jsonb),
      ('statement',   'a4p', 'Customer Statement',      true,  '{"header_title":"ACCOUNT STATEMENT","show_logo":true,"show_gstin":true,"show_hsn":false,"show_tax_breakup":false,"show_qr":false,"footer_text":"Please remit overdue balances."}'::jsonb)
    ) AS t(doc_type, paper, name, is_default, cfg)
  LOOP
    INSERT INTO print_templates (id, tenant_id, doc_type, paper, name, is_default, current_version)
    VALUES (gen_random_uuid(), p_tenant, rec.doc_type, rec.paper, rec.name, rec.is_default, 1)
    ON CONFLICT DO NOTHING
    RETURNING id INTO v_tpl;

    IF v_tpl IS NOT NULL THEN
      INSERT INTO print_template_versions (id, tenant_id, template_id, version, config)
      VALUES (gen_random_uuid(), p_tenant, v_tpl, 1, rec.cfg)
      ON CONFLICT DO NOTHING;
    END IF;
  END LOOP;
END
$$;

REVOKE ALL ON FUNCTION seed_print_templates(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION seed_print_templates(uuid) TO nexus_app;

-- Seed existing tenants before enabling RLS.
SELECT seed_print_templates(id) FROM tenants;

ALTER TABLE print_templates ENABLE ROW LEVEL SECURITY;
ALTER TABLE print_templates FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON print_templates
  USING (tenant_id = app_current_tenant())
  WITH CHECK (tenant_id = app_current_tenant());

ALTER TABLE print_template_versions ENABLE ROW LEVEL SECURITY;
ALTER TABLE print_template_versions FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON print_template_versions
  USING (tenant_id = app_current_tenant())
  WITH CHECK (tenant_id = app_current_tenant());

GRANT SELECT, INSERT, UPDATE, DELETE ON print_templates, print_template_versions TO nexus_app;
