# GST scenario pack — rule set in-gst/2017-07

_Generated from `server/internal/modules/taxes/gst/scenarios_test.go`. Do not edit by hand;
run `UPDATE_GST_SHEET=1 go test ./internal/modules/taxes/gst/` after changing a case._

Status: **provisional — not signed off** (R8). Supplier fixture: registered in state 27 (Maharashtra).
Rows refer to [gst-decision-table.md](gst-decision-table.md).

| # | Area | Case | Facts | Expected rows | Place of supply | Tax | Document |
|---|---|---|---|---|---|---|---|
| 1 | Registered recipient | delivery within the state | supplier gst_regular; recipient registered; supplier moves goods to 27 | T3+S1 | 27 | CGST+SGST | tax_invoice |
| 2 | Registered recipient | delivery to another state | supplier gst_regular; recipient registered; supplier moves goods to 29 | T3+S1 | 29 | IGST | tax_invoice |
| 3 | Registered recipient | over the counter | supplier gst_regular; recipient registered; no movement; goods at 27 | T4+S1 | 27 | CGST+SGST | tax_invoice |
| 4 | Registered recipient | out-of-state buyer collects at the counter (location of goods governs) | supplier gst_regular; recipient registered; no movement; goods at 27; billing 29 | T4+S1 | 27 | CGST+SGST | tax_invoice |
| 5 | Registered recipient | composition-registered recipient is treated as registered | supplier gst_regular; recipient composition; supplier moves goods to 24 | T3+S1 | 24 | IGST | tax_invoice |
| 6 | Registered recipient | delivery without a termination state | supplier gst_regular; recipient registered; supplier moves goods to (not given) | — | — | VALIDATION_FAILED (missing movement_termination_state) | — |
| 7 | Registered recipient | over the counter without the goods location | supplier gst_regular; recipient registered; no movement | — | — | VALIDATION_FAILED (missing goods_location_state) | — |
| 8 | Unregistered recipient | address in the state | supplier gst_regular; recipient unregistered; no movement; billing 27 | T5+S1 | 27 | CGST+SGST | tax_invoice |
| 9 | Unregistered recipient | address in another state | supplier gst_regular; recipient unregistered; no movement; billing 29 | T5+S1 | 29 | IGST | tax_invoice |
| 10 | Unregistered recipient | billing ≠ delivery address: delivery address governs | supplier gst_regular; recipient unregistered; supplier moves goods to 29; billing 27; delivery 29 | T5+S1 | 29 | IGST | tax_invoice |
| 11 | Unregistered recipient | no address recorded: supplier's location | supplier gst_regular; recipient unregistered; supplier moves goods to 29 | T5+S1 | 27 | CGST+SGST | tax_invoice |
| 12 | Unregistered recipient | over the counter, no address | supplier gst_regular; recipient unregistered; no movement; goods at 27 | T5+S1 | 27 | CGST+SGST | tax_invoice |
| 13 | Unregistered recipient | over the counter, out-of-state address recorded ((ca) overrides (c)) | supplier gst_regular; recipient unregistered; no movement; goods at 27; billing 29 | T5+S1 | 29 | IGST | tax_invoice |
| 14 | Bill-to-ship-to | registered, third party in the supplier's state, goods shipped out of state | supplier gst_regular; recipient registered; bill-to-ship-to, third party in 27; supplier moves goods to 29 | T2+S1 | 27 | CGST+SGST | tax_invoice |
| 15 | Bill-to-ship-to | registered, third party in another state | supplier gst_regular; recipient registered; bill-to-ship-to, third party in 29; supplier moves goods to 27 | T2+S1 | 29 | IGST | tax_invoice |
| 16 | Bill-to-ship-to | unregistered recipient with third-party direction | supplier gst_regular; recipient unregistered; bill-to-ship-to, third party in 27; no movement; billing 27 | — | — | TAX_RULE_UNRESOLVED | — |
| 17 | Bill-to-ship-to | third party's state missing | supplier gst_regular; recipient registered; bill-to-ship-to, third party in (not given); no movement | — | — | VALIDATION_FAILED (missing third_party_state_code) | — |
| 18 | SEZ | SEZ unit in the same state: always IGST | supplier gst_regular; recipient sez; supplier moves goods to 27 | T1+T3+S1 | 27 | IGST | tax_invoice |
| 19 | SEZ | SEZ unit collects at the counter | supplier gst_regular; recipient sez; no movement; goods at 27 | T1+T4+S1 | 27 | IGST | tax_invoice |
| 20 | SEZ | composition supplier to an SEZ unit | supplier gst_composition; recipient sez; no movement; goods at 27 | — | — | TAX_STATUTORY_BLOCK | — |
| 21 | Composition dealer | intra-state sale: Bill of Supply, no tax | supplier gst_composition; recipient unregistered; no movement; goods at 27 | T5+S2 | 27 | none | bill_of_supply |
| 22 | Composition dealer | inter-state delivery: blocked | supplier gst_composition; recipient registered; supplier moves goods to 29 | — | — | TAX_STATUTORY_BLOCK | — |
| 23 | Composition dealer | fact correction to an out-of-state address re-runs and is blocked | supplier gst_composition; recipient unregistered; no movement; goods at 27; delivery 29 | — | — | TAX_STATUTORY_BLOCK | — |
| 24 | Unregistered supplier | local sale: no GST | supplier unregistered; recipient unregistered; no movement; goods at 27 | T5+S3 | 27 | none | bill_of_supply |
| 25 | Unregistered supplier | inter-state sale: blocked (registration required) | supplier unregistered; recipient registered; supplier moves goods to 29 | — | — | TAX_STATUTORY_BLOCK | — |
| 26 | Scope | services are out of V1 | supplier gst_regular; recipient registered; services; no movement | — | — | TAX_RULE_UNRESOLVED | — |

Rounding (A9): each component is computed per line and rounded half-up to 2 decimals;
CGST and SGST are each rounded separately. See `TestComputeAmountsAndRounding` for the amounts checked.
