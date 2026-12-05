# GST decision table: rule set `in-gst/2017-07`

**Status: provisional, not signed off (R8).** NexusOS makes no GST-compliance claim until a GST practitioner signs off this table and the [scenario pack](gst-scenarios.md). Until then the engine refuses to run in production.

The rows below are data. They are seeded into `tax_rule_rows` by migration `000006` and defined in code by `gst.Version2017()`. An integration test checks that the database seed and the code definition are identical, so the scenario pack tests exactly what runs.

## How a sale is evaluated

1. **Facts are captured, never conclusions.** A sale records the supplier registration (from the selling branch's business entity), the recipient's GST status, whether a third person directed the delivery, whether the supplier moves the goods and where that movement ends, where the goods are at delivery, and the billing and delivery address states. Nobody enters a place of supply or a tax amount.
2. **Place-of-supply row.** Exactly one `place_of_supply` row must match. If none matches, several match, or the match is `unresolved`, the sale fails with `TAX_RULE_UNRESOLVED`. The engine never chooses between clauses.
3. **SEZ (T1)** forces the supply to be inter-state. The place of supply is then found by evaluating T2–T4 as if the recipient were registered.
4. **Supplier row.** Exactly one `supplier` row must match the supplier's regime. It decides the document (tax invoice or Bill of Supply) and whether tax is charged.
5. **Statutory blocks** are checked last, on the final facts (see below).
6. **Amounts.** Each line's tax is value × rate ÷ 100, rounded half-up to 2 decimals (A9). Intra-state supplies split the rate into CGST and SGST at half each, and each half is rounded on its own. Inter-state supplies charge IGST at the full rate. Cess, if any, applies in both cases. A Bill of Supply charges no tax.

A composition recipient counts as registered for place of supply.

## Place-of-supply rows

| Row | When | Place of supply | Provision | Status |
|---|---|---|---|---|
| T1 | Recipient is an SEZ developer or unit | As T2–T4 for a registered recipient; always inter-state | IGST Act s.7(5)(b) + s.10 | provisional |
| T2 | Registered recipient; goods delivered on a third person's direction (bill-to-ship-to) | The third person's principal place of business | IGST Act s.10(1)(b) | provisional |
| T3 | Registered recipient; no third person; supplier moves the goods | Where the movement ends | IGST Act s.10(1)(a) | provisional |
| T4 | Registered recipient; no third person; no movement (over the counter, pickup) | Where the goods are at delivery | IGST Act s.10(1)(c) | provisional |
| T5 | Unregistered recipient; no third person | Address recorded on the invoice: the delivery address if there is one, else the billing address, else the supplier's own state | IGST Act s.10(1)(ca), overriding (a) and (c) | provisional (starting hypothesis, follows the CBIC 2024 clarification) |
| T6 | Unregistered recipient; goods delivered on a third person's direction | Not settled | Interaction of s.10(1)(ca) and s.10(1)(b) | **unresolved**: the sale is refused with `TAX_RULE_UNRESOLVED` |

## Supplier rows

| Row | Supplier regime | Document | Tax charged | Provision | Status |
|---|---|---|---|---|---|
| S1 | Regular GST registration | Tax invoice | Yes | CGST Act s.31 | provisional |
| S2 | Composition | Bill of Supply, with the declaration "composition taxable person, not eligible to collect tax on supplies" | No | CGST Act s.10, s.31(3)(c) | provisional |
| S3 | Not registered | Bill of Supply | No | Supplier not registered under GST | provisional |

## Statutory blocks

These are in code, not in the table, and nothing can override them: no permission, role or flag. A blocked sale fails with `TAX_STATUTORY_BLOCK`, and the error names the block and the provision.

| Block | When | Provision |
|---|---|---|
| `composition_inter_state` | Composition supplier, inter-state supply of goods (including to an SEZ) | CGST Act s.10(2)(c) |
| `unregistered_inter_state` | Unregistered supplier, inter-state taxable supply of goods | CGST Act s.24(i) |

## Versions (R7)

A rule set has an effective-from date and, once replaced, an effective-to date. A sale is evaluated with the rule set and the tax rates in effect on its supply date, and the rule version is stored with the result, so an old invoice can always be recomputed exactly as it was issued. A new interpretation is a new rule set version. Released versions are never edited in place.

## Validation statuses and the release gate (R8)

| Status | Meaning |
|---|---|
| `draft` | Being written; not usable outside development |
| `provisional` | Our reading of the law, not yet reviewed by a practitioner |
| `signed_off` | Reviewed and signed off by a GST practitioner |
| `unresolved` | We don't know the answer; any sale that reaches this row is refused |

A rule set is released only when the set and **every** row are `signed_off`. In production (`APP_ENV=production`) the tax service refuses any rule set that is not released. In development and staging it runs provisional sets, and every result carries `validation_status` so the screens can show that.

### Sign-off checklist for the practitioner

- [ ] Rows T1–T5 and their provisions
- [ ] Settle T6 (unregistered recipient, bill-to-ship-to)
- [ ] Rows S1–S3, including the composition declaration text
- [ ] Both statutory blocks
- [ ] Rounding (A9): per line, half-up, CGST and SGST rounded separately
- [ ] Every case in [gst-scenarios.md](gst-scenarios.md)
- [ ] Invoice, Bill of Supply and credit note formats (billing phases)

## Not covered yet

- **Services:** out of V1. The engine refuses any `supply_kind` other than `goods`.
- **Issuance timing, consolidated invoices and cancellation:** belong to the billing phases (5–7, R3 and R9). They will be added to the scenario pack there.
- **Reverse charge, exports and e-invoicing (IRN):** not in V1.
