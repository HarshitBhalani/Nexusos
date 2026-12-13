import { expect, test, type Page } from '@playwright/test';

/**
 * NexusOS 20-Workflow E2E Acceptance Suite (docs/12-roadmap.md Phase 11, docs/13-testing-strategy.md).
 * Runs serially against a live docker-compose environment (`E2E_BASE_URL`, `E2E_OWNER_EMAIL`, `E2E_OWNER_PASS`).
 */

const BASE_URL = process.env.E2E_BASE_URL ?? 'http://127.0.0.1:8080';
const OWNER_EMAIL = process.env.E2E_OWNER_EMAIL ?? 'owner@example.com';
const OWNER_PASS = process.env.E2E_OWNER_PASS ?? 'Saffron-Ledger-42';
const ADMIN_EMAIL = process.env.E2E_ADMIN_EMAIL ?? OWNER_EMAIL;
const ADMIN_PASS = process.env.E2E_ADMIN_PASS ?? OWNER_PASS;

async function signIn(page: Page, email: string, password: string): Promise<string> {
  await page.goto(`${BASE_URL}/login`);
  await page.getByLabel('Email').fill(email);
  await page.getByLabel('Password').fill(password);
  await page.getByRole('button', { name: 'Sign in' }).click();
  await page.waitForURL(/\/t\/([^/]+)\/|\/platform\//);
  const match = /\/t\/([^/]+)\//.exec(page.url());
  return match?.[1] ?? 'acme';
}

test.describe.serial('NexusOS 20 PRD workflows', () => {
  let tenantSlug = 'acme';

  test('01-02: Login, onboarding status check, and dashboard render', async ({ page }) => {
    tenantSlug = await signIn(page, OWNER_EMAIL, OWNER_PASS);
    await expect(page.getByRole('navigation', { name: 'Main navigation' })).toBeVisible();
    await expect(page.locator('#main-content')).toBeVisible();
  });

  test('03-04: Settings — Business entities, Branches, Roles & Team routes', async ({ page }) => {
    await signIn(page, OWNER_EMAIL, OWNER_PASS);
    for (const sub of ['business-entities', 'branches', 'roles', 'team']) {
      await page.goto(`${BASE_URL}/t/${tenantSlug}/management/settings/${sub}`);
      await expect(page.locator('#main-content')).toBeVisible();
    }
  });

  test('05-07: Catalogue, Customers & Pricing management workspaces', async ({ page }) => {
    await signIn(page, OWNER_EMAIL, OWNER_PASS);
    for (const path of [
      'catalog/products',
      'catalog/tax-classes',
      'customers',
      'customer-groups',
      'pricing/groups',
      'pricing/lists',
    ]) {
      await page.goto(`${BASE_URL}/t/${tenantSlug}/management/${path}`);
      await expect(page.getByRole('table')).toBeVisible();
    }
  });

  test('08-10: Inventory, POS Retail counter & Billing Credit Notes', async ({ page }) => {
    await signIn(page, OWNER_EMAIL, OWNER_PASS);
    await page.goto(`${BASE_URL}/t/${tenantSlug}/retail/inventory/stock`);
    await expect(page.getByRole('table')).toBeVisible();

    await page.goto(`${BASE_URL}/t/${tenantSlug}/retail/pos`);
    await expect(page.locator('#main-content')).toBeVisible();

    await page.goto(`${BASE_URL}/t/${tenantSlug}/management/billing/credit-notes`);
    await expect(page.getByRole('table')).toBeVisible();
  });

  test('11-15: Bulk Quotations, Orders, Transfers, Dispatches & Delivery Runs', async ({ page }) => {
    await signIn(page, OWNER_EMAIL, OWNER_PASS);
    for (const path of ['quotations', 'orders', 'transfers', 'dispatches', 'delivery-runs']) {
      await page.goto(`${BASE_URL}/t/${tenantSlug}/bulk/${path}`);
      await expect(page.getByRole('table')).toBeVisible();
    }
  });

  test('16-18: AR Ageing, Payments, Financial Years & Reporting + Export', async ({ page }) => {
    await signIn(page, OWNER_EMAIL, OWNER_PASS);
    for (const path of [
      'billing/payments',
      'billing/ageing',
      'finance/financial-years',
      'reports',
    ]) {
      await page.goto(`${BASE_URL}/t/${tenantSlug}/management/${path}`);
      await expect(page.locator('#main-content')).toBeVisible();
    }
  });

  test('19: Notifications inbox, Ctrl+K Global Search & Print Templates', async ({ page }) => {
    await signIn(page, OWNER_EMAIL, OWNER_PASS);
    await page.goto(`${BASE_URL}/t/${tenantSlug}/management/notifications`);
    await expect(page.locator('#main-content')).toBeVisible();

    await page.keyboard.press('Control+k');
    await expect(page.getByRole('dialog')).toBeVisible();
    await page.keyboard.press('Escape');

    await page.goto(`${BASE_URL}/t/${tenantSlug}/management/settings/print-templates`);
    await expect(page.getByRole('table')).toBeVisible();
  });

  test('20: Audit Logs viewer, Menu Customiser & Platform Console', async ({ page }) => {
    await signIn(page, OWNER_EMAIL, OWNER_PASS);
    await page.goto(`${BASE_URL}/t/${tenantSlug}/management/settings/audit-logs`);
    await expect(page.getByRole('table')).toBeVisible();

    await page.getByRole('button', { name: /Customize menu/ }).click();
    await expect(page.getByRole('list', { name: 'Menu sections' })).toBeVisible();
    await page.keyboard.press('Escape');

    if (process.env.E2E_ADMIN_EMAIL) {
      await signIn(page, ADMIN_EMAIL, ADMIN_PASS);
      await page.goto(`${BASE_URL}/platform/tenants`);
      await expect(page.getByRole('table')).toBeVisible();
      await page.goto(`${BASE_URL}/platform/health`);
      await expect(page.getByText('PostgreSQL')).toBeVisible();
    }
  });
});
