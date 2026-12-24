import http from 'k6/http';
import { check, sleep } from 'k6';
import { Trend, Rate } from 'k6/metrics';

/**
 * NexusOS NFR load test suite (docs/01-product-requirements.md, docs/12-roadmap.md):
 *   - Reads: p95 < 300ms at 50 concurrent users per tenant
 *   - Writes / postings: p95 < 600ms
 *   - POS checkout / quote: p95 < 1000ms
 *
 * Run against staging / docker-compose:
 * The write path creates customers: run it against a disposable tenant.
 *
 *   k6 run -e BASE_URL=http://localhost:8080 -e EMAIL=owner@acme.in -e PASSWORD=... deploy/load/k6-nfr.js
 */

const readLatency = new Trend('nx_read_latency_ms', true);
const writeLatency = new Trend('nx_write_latency_ms', true);
const posLatency = new Trend('nx_pos_latency_ms', true);
const unexpectedFailures = new Rate('nx_unexpected_failures');

export const options = {
  stages: [
    { duration: '30s', target: 15 },
    { duration: '1m', target: 50 },
    { duration: '30s', target: 0 },
  ],
  thresholds: {
    http_req_failed: ['rate<0.01'],
    nx_unexpected_failures: ['rate<0.01'],
    nx_read_latency_ms: ['p(95)<300'],
    nx_write_latency_ms: ['p(95)<600'],
    nx_pos_latency_ms: ['p(95)<1000'],
  },
};

const BASE_URL = __ENV.BASE_URL || 'http://127.0.0.1:8080';
const EMAIL = __ENV.EMAIL || '';
const PASSWORD = __ENV.PASSWORD || '';

export function setup() {
  if (!EMAIL || !PASSWORD) {
    throw new Error('Set EMAIL and PASSWORD env vars before running k6-nfr.js');
  }
  const res = http.post(
    `${BASE_URL}/api/v1/auth/login`,
    JSON.stringify({ email: EMAIL, password: PASSWORD }),
    { headers: { 'Content-Type': 'application/json' } },
  );
  check(res, { 'login succeeded': (r) => r.status === 200 });
  const body = res.json();
  const token = body && body.data ? body.data.access_token : '';
  if (!token) {
    throw new Error(`Login failed (${res.status}): ${res.body}`);
  }
  return { token };
}

export default function (data) {
  const headers = {
    Authorization: `Bearer ${data.token}`,
    'Content-Type': 'application/json',
  };

  // 1. Health probe
  const h = http.get(`${BASE_URL}/healthz`);
  check(h, { 'healthz ok': (r) => r.status === 200 });

  // 2. Read paths (p95 < 300ms)
  const readPaths = [
    '/api/v1/me',
    '/api/v1/orders?page=1&page_size=25',
    '/api/v1/customers?page=1&page_size=25',
    '/api/v1/invoices?page=1&page_size=25',
    '/api/v1/search?q=a',
    '/api/v1/audit-logs?page=1&page_size=25',
    '/api/v1/reports/sales_register?page=1&page_size=25',
  ];
  for (const path of readPaths) {
    const r = http.get(`${BASE_URL}${path}`, { headers });
    readLatency.add(r.timings.duration);
    const ok = check(r, { [`GET ${path} < 500`]: (resp) => resp.status >= 200 && resp.status < 400 });
    unexpectedFailures.add(!ok);
  }

  // 3. Pricing / quotation calculation (p95 < 600ms / < 1000ms)
  const branchesRes = http.get(`${BASE_URL}/api/v1/branches`, { headers });
  const branches = branchesRes.status === 200 ? branchesRes.json().data : [];
  if (Array.isArray(branches) && branches.length > 0) {
    const branchId = branches[0].id;
    const productsRes = http.get(`${BASE_URL}/api/v1/products?page=1&page_size=5`, { headers });
    const products = productsRes.status === 200 ? productsRes.json().data : [];
    // The product list carries each product's default variant (catalog.Product).
    const variantId =
      Array.isArray(products) && products.length > 0 && products[0].default_variant ? products[0].default_variant.id : null;
    if (variantId) {
      const q = http.post(
        `${BASE_URL}/api/v1/pos/quote`,
        JSON.stringify({ branch_id: branchId, lines: [{ variant_id: variantId, qty: '1' }] }),
        { headers },
      );
      posLatency.add(q.timings.duration);
      writeLatency.add(q.timings.duration);
      const ok = check(q, { 'POST /pos/quote 200': (resp) => resp.status === 200 });
      unexpectedFailures.add(!ok);
    }
  }

  // 4. Write path (p95 < 600ms): a customer per iteration, so the load
  //    includes inserts, audit rows and search indexing, not only reads.
  const name = `Load Buyer ${__VU}-${__ITER}-${Date.now()}`;
  const c = http.post(
    `${BASE_URL}/api/v1/customers`,
    JSON.stringify({ name, type: 'retail', phone: `9${String(Date.now()).slice(-9)}` }),
    { headers },
  );
  writeLatency.add(c.timings.duration);
  unexpectedFailures.add(!check(c, { 'POST /customers 201': (resp) => resp.status === 201 }));

  sleep(0.5);
}
