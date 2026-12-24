CREATE OR REPLACE FUNCTION expire_stock_reservations(p_limit integer) RETURNS integer
  LANGUAGE plpgsql SET search_path = public
  AS $$
DECLARE
  r       record;
  done    integer := 0;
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
    done := done + 1;
  END LOOP;
  RETURN done;
END
$$;

REVOKE INSERT ON outbox_events FROM nexus_platform;
DROP POLICY IF EXISTS platform_reservation_expiry ON orders;
REVOKE SELECT (id, tenant_id, number, branch_id, created_by) ON orders FROM nexus_platform;
