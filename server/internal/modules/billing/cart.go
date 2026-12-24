package billing

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"
)

// PriceSnapshot is a price taken earlier and stored on a document line (R4).
// Pricing a line with a snapshot keeps it exactly; it is never re-resolved.
type PriceSnapshot struct {
	UnitPrice     decimal.Decimal
	StandardPrice decimal.Decimal
	Source        string
	RefID         *uuid.UUID
	Overridden    bool
}

// CartLine is one line to price. At most one of UnitPrice (a manual price)
// and Snapshot is set; with neither, the price is resolved (A5).
type CartLine struct {
	VariantID       uuid.UUID
	Qty             decimal.Decimal
	UnitPrice       *decimal.Decimal
	DiscountAmount  *decimal.Decimal
	DiscountPercent *decimal.Decimal
	Snapshot        *PriceSnapshot
}

// CartInput is a priced document's context: branch, buyer, channel and the
// pricing date (nil = the branch's business date).
type CartInput struct {
	BranchID   uuid.UUID
	CustomerID *uuid.UUID
	Channel    string
	Date       *time.Time
	// DeliveryState is the ship-to state when the supplier delivers the
	// goods; nil means the goods are collected at the branch.
	DeliveryState *string
	Lines         []CartLine
}

// PricedCart is a cart priced and taxed in the caller's transaction. Field
// errors use the paths lines[i].*, in the order of CartInput.Lines.
type PricedCart struct {
	Quote
	BusinessEntityID uuid.UUID
	BranchToday      time.Time
	Total            decimal.Decimal
}

// PriceCartTx prices and taxes lines exactly as the till does (R4, R6, A9),
// for other documents such as orders. It checks items, unit decimals and
// discounts, but not who may give discounts or change prices: the caller does.
func (s *Service) PriceCartTx(ctx context.Context, tx pgx.Tx, in CartInput) (PricedCart, error) {
	lines := make([]cleanSaleLine, len(in.Lines))
	for i, l := range in.Lines {
		lines[i] = cleanSaleLine{variantID: l.VariantID, qty: l.Qty, price: l.UnitPrice, discountAmt: l.DiscountAmount,
			discountPct: l.DiscountPercent, snapshot: l.Snapshot}
	}
	b, err := s.build(ctx, tx, buildOpts{branchID: in.BranchID, customerID: in.CustomerID, channel: in.Channel,
		date: in.Date, deliveryState: in.DeliveryState}, lines)
	if err != nil {
		return PricedCart{}, err
	}
	return PricedCart{Quote: b.quote(), BusinessEntityID: b.prep.Supplier.BusinessEntityID, BranchToday: b.branch.Today,
		Total: b.total}, nil
}
