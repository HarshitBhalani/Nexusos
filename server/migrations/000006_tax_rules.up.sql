-- GST rule sets (R6, R7, R8). Global, not tenant data: every tenant is taxed
-- by the same law. The API and worker can only read them; new versions arrive
-- by migration. The seed below must equal gst.Version2017() — an integration
-- test compares them.

CREATE TABLE tax_rule_sets (
  id                uuid        NOT NULL PRIMARY KEY DEFAULT gen_random_uuid(),
  jurisdiction      text        NOT NULL CHECK (jurisdiction IN ('IN-GST')),
  version           text        NOT NULL UNIQUE CHECK (version ~ '^[a-z0-9-]+/[0-9]{4}-[0-9]{2}[a-z0-9.-]*$'),
  effective_from    date        NOT NULL,
  effective_to      date        CHECK (effective_to IS NULL OR effective_to > effective_from),
  validation_status text        NOT NULL CHECK (validation_status IN ('draft', 'provisional', 'signed_off', 'unresolved')),
  signed_off_by     text,
  signed_off_at     timestamptz,
  notes             text        NOT NULL DEFAULT '',
  created_at        timestamptz NOT NULL DEFAULT now(),
  CHECK ((validation_status = 'signed_off') = (signed_off_by IS NOT NULL AND signed_off_at IS NOT NULL)),
  -- One rule set in effect per jurisdiction on any date (R7).
  CONSTRAINT tax_rule_sets_no_overlap EXCLUDE USING gist (
    jurisdiction WITH =, daterange(effective_from, effective_to, '[)') WITH &&)
);

CREATE TABLE tax_rule_rows (
  id                uuid    NOT NULL PRIMARY KEY DEFAULT gen_random_uuid(),
  rule_set_id       uuid    NOT NULL REFERENCES tax_rule_sets (id) ON DELETE CASCADE,
  row_key           text    NOT NULL CHECK (row_key ~ '^[A-Z][0-9]{1,3}$'),
  kind              text    NOT NULL CHECK (kind IN ('place_of_supply', 'supplier')),
  position          integer NOT NULL,
  conditions        jsonb   NOT NULL CHECK (jsonb_typeof(conditions) = 'object'),
  provision         text    NOT NULL,
  outcome           jsonb   NOT NULL CHECK (jsonb_typeof(outcome) = 'object'),
  validation_status text    NOT NULL CHECK (validation_status IN ('draft', 'provisional', 'signed_off', 'unresolved')),
  notes             text    NOT NULL DEFAULT '',
  UNIQUE (rule_set_id, row_key),
  UNIQUE (rule_set_id, position)
);

GRANT SELECT ON tax_rule_sets, tax_rule_rows TO nexus_app, nexus_platform;

-- ───────────────────────── Seed: in-gst/2017-07 ─────────────────────────

WITH rs AS (
  INSERT INTO tax_rule_sets (jurisdiction, version, effective_from, validation_status, notes)
  VALUES ('IN-GST', 'in-gst/2017-07', DATE '2017-07-01', 'provisional',
          'Awaiting GST practitioner sign-off (R8). See docs/compliance/gst-decision-table.md.')
  RETURNING id
)
INSERT INTO tax_rule_rows (rule_set_id, row_key, kind, position, conditions, provision, outcome, validation_status, notes)
SELECT rs.id, v.row_key, v.kind, v.position, v.conditions::jsonb, v.provision, v.outcome::jsonb, v.status, v.notes
FROM rs, (VALUES
  ('T1', 'place_of_supply', 10,
   '{"recipient": "sez"}',
   'IGST Act s.7(5)(b) + s.10',
   '{"place_of_supply": "as_registered", "force_inter_state": true}',
   'provisional',
   'Supply to an SEZ developer/unit is always inter-state; place of supply per the s.10 rows.'),
  ('T2', 'place_of_supply', 20,
   '{"recipient": "registered", "third_party_direction": true}',
   'IGST Act s.10(1)(b)',
   '{"place_of_supply": "third_party_principal_place"}',
   'provisional',
   'Bill-to-ship-to: principal place of business of the third person.'),
  ('T3', 'place_of_supply', 30,
   '{"recipient": "registered", "third_party_direction": false, "supplier_moves_goods": true}',
   'IGST Act s.10(1)(a)',
   '{"place_of_supply": "movement_termination"}',
   'provisional',
   'Where movement terminates for delivery to the recipient.'),
  ('T4', 'place_of_supply', 40,
   '{"recipient": "registered", "third_party_direction": false, "supplier_moves_goods": false}',
   'IGST Act s.10(1)(c)',
   '{"place_of_supply": "goods_location_at_delivery"}',
   'provisional',
   'No movement (over the counter / pickup): location of the goods at delivery.'),
  ('T5', 'place_of_supply', 50,
   '{"recipient": "unregistered", "third_party_direction": false}',
   'IGST Act s.10(1)(ca), overriding (a) and (c)',
   '{"place_of_supply": "recipient_address"}',
   'provisional',
   'Recipient address recorded on the invoice; the delivery address where billing and delivery differ (CBIC 2024 clarification); the supplier''s location when no address is recorded. Starting hypothesis.'),
  ('T6', 'place_of_supply', 60,
   '{"recipient": "unregistered", "third_party_direction": true}',
   'Interaction of IGST Act s.10(1)(ca) and s.10(1)(b) not settled',
   '{}',
   'unresolved',
   'Blocks finalisation with TAX_RULE_UNRESOLVED until resolved by a GST practitioner.'),
  ('S1', 'supplier', 110,
   '{"supplier_regime": "gst_regular"}',
   'CGST Act s.31',
   '{"doc_kind": "tax_invoice", "charge_tax": true}',
   'provisional',
   'Regular registered supplier issues a tax invoice.'),
  ('S2', 'supplier', 120,
   '{"supplier_regime": "gst_composition"}',
   'CGST Act s.10, s.31(3)(c)',
   '{"doc_kind": "bill_of_supply", "charge_tax": false, "declaration": "composition taxable person, not eligible to collect tax on supplies"}',
   'provisional',
   'Composition supplier issues a Bill of Supply; no tax charged. Inter-state goods supplies are blocked in code.'),
  ('S3', 'supplier', 130,
   '{"supplier_regime": "unregistered"}',
   'Supplier not registered under GST',
   '{"doc_kind": "bill_of_supply", "charge_tax": false}',
   'provisional',
   'Unregistered supplier charges no GST. Inter-state taxable supply requires registration (CGST s.24) — blocked in code.')
) AS v(row_key, kind, position, conditions, provision, outcome, status, notes);
