-- R1: when a reservation expires, the order's owner is notified. The expiry
-- job now writes one outbox event per affected order in the same
-- transaction as the release; the notification dispatcher delivers it.

-- The job (nexus_platform) reads only the order header fields it needs.
GRANT SELECT (id, tenant_id, number, branch_id, created_by) ON orders TO nexus_platform;
CREATE POLICY platform_reservation_expiry ON orders FOR SELECT TO nexus_platform USING (true);
GRANT INSERT ON outbox_events TO nexus_platform;

CREATE OR REPLACE FUNCTION expire_stock_reservations(p_limit integer) RETURNS integer
  LANGUAGE plpgsql SET search_path = public
  AS $$
DECLARE
  r         record;
  o         record;
  done      integer := 0;
  v_orders  uuid[] := '{}';
BEGIN
  IF p_limit < 1 OR p_limit > 10000 THEN
    RAISE EXCEPTION 'p_limit must be between 1 and 10000';
  END IF;
  FOR r IN
    SELECT id, tenant_id, branch_id, variant_id, order_id, order_item_id, qty, expires_at
    FROM stock_reservations
    WHERE status = 'active' AND expires_at <= now()
    ORDER BY tenant_id, branch_id, variant_id, id
    LIMIT p_limit
    FOR UPDATE SKIP LOCKED
  LOOP
    UPDATE stock_balances SET reserved = reserved - r.qty
      WHERE tenant_id = r.tenant_id AND branch_id = r.branch_id AND variant_id = r.variant_id;
    UPDATE stock_reservations SET status = 'expired', released_at = now(), released_reason = 'expired'
      WHERE id = r.id;
    INSERT INTO audit_logs (id, tenant_id, actor_type, action, entity_type, entity_id, before, after)
    VALUES (gen_random_uuid(), r.tenant_id, 'system', 'order.reservation_expired', 'order', r.order_id,
            jsonb_build_object('status', 'active'),
            jsonb_build_object('status', 'expired', 'order_item_id', r.order_item_id, 'variant_id', r.variant_id,
                               'branch_id', r.branch_id, 'qty', r.qty, 'expires_at', r.expires_at));
    IF NOT r.order_id = ANY (v_orders) THEN
      v_orders := v_orders || r.order_id;
    END IF;
    done := done + 1;
  END LOOP;

  -- One notification per order, to whoever created it.
  FOR o IN SELECT id, tenant_id, number, branch_id, created_by FROM orders WHERE id = ANY (v_orders) LOOP
    INSERT INTO outbox_events (id, tenant_id, event_type, aggregate_type, aggregate_id, payload)
    VALUES (gen_random_uuid(), o.tenant_id, 'orders.reservation_expired', 'order', o.id,
            jsonb_build_object('order_number', o.number, 'branch_id', o.branch_id,
                               'recipient_user_ids', jsonb_build_array(o.created_by)));
  END LOOP;
  RETURN done;
END
$$;
