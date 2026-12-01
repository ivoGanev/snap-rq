import { expect, test, type Page } from '@playwright/test';
import { openApp, STUB } from './app';

// Importing from a URL and keeping it in sync, as a user does it: the import
// dialog, the review, the sidebar badge. The stub server serves the spec
// (/openapi/<key>) and switches it to a second version on request.

const unique = () => `${Date.now()}-${Math.floor(Math.random() * 1e6)}`;

const collection = (page: Page, name: string) =>
  page.locator(`.group-list-item[data-item-kind="collection"][data-item-name="${name}"]`);

async function openImport(page: Page): Promise<void> {
  await openApp(page);
  await page.locator('.sidebar-toolbar').getByRole('button', { name: 'Collections', exact: true }).click();
  await page.getByRole('button', { name: 'New collection, request or import' }).click();
  await page.locator('.context-menu-item', { hasText: 'Import…' }).click();
  await expect(page.locator('.import-dialog')).toBeVisible();
}

const dialog = (page: Page) => page.locator('.import-dialog');

const row = (page: Page, name: string) => dialog(page).locator('.import-item', { hasText: name });

export function importSyncTests(): void {
  test('imports from a URL that needs a token', async ({ page }) => {
    const key = unique();
    await openImport(page);

    await dialog(page).getByRole('button', { name: 'URL', exact: true }).click();
    await dialog(page).getByPlaceholder('https://api.example.com/openapi.json').fill(`${STUB}/openapi-private/${key}`);
    await dialog(page).getByText('Needs a token').click();
    await dialog(page).locator('input[type="password"]').fill('e2e-token');
    await dialog(page).getByRole('button', { name: 'Preview' }).click();

    await expect(row(page, 'List pets').locator('.import-status')).toHaveText('new');
    await expect(row(page, 'Add a pet').locator('.import-status')).toHaveText('new');
    await expect(dialog(page).locator('.import-head', { hasText: `pets-${key}` })).toContainText('new collection');

    await dialog(page).getByRole('button', { name: 'Import 2' }).click();
    await expect(dialog(page)).toHaveCount(0);
    await expect(collection(page, `pets-${key}`)).toBeVisible();
  });

  test('a wrong token shows the error and stays on the source', async ({ page }) => {
    await openImport(page);
    await dialog(page).getByRole('button', { name: 'URL', exact: true }).click();
    await dialog(page).getByPlaceholder('https://api.example.com/openapi.json').fill(`${STUB}/openapi-private/${unique()}`);
    await dialog(page).getByRole('button', { name: 'Preview' }).click();

    await expect(dialog(page).locator('.import-error')).toContainText('401');
    await expect(dialog(page).getByRole('button', { name: 'Preview' })).toBeVisible();
  });

  test('a source kept in sync shows a badge when it changes, and the review clears it', async ({ page }) => {
    const key = unique();
    const name = `pets-${key}`;
    await openImport(page);

    await dialog(page).getByRole('button', { name: 'URL', exact: true }).click();
    await dialog(page).getByPlaceholder('https://api.example.com/openapi.json').fill(`${STUB}/openapi/${key}`);
    await dialog(page).getByText('Keep in sync').click();
    await dialog(page).getByRole('button', { name: 'Preview' }).click();
    await dialog(page).getByRole('button', { name: 'Import 2' }).click();
    await expect(collection(page, name).locator('.sync-icon')).toBeVisible();

    await fetch(`${STUB}/openapi/${key}/v2`);
    await collection(page, name).click({ button: 'right' });
    await page.locator('.context-menu-item', { hasText: 'Check source now' }).click();
    const badge = collection(page, name).locator('.sync-badge');
    await expect(badge).toHaveText('2');

    await badge.click();
    await expect(dialog(page).locator('.overlay-title')).toHaveText('Review source changes');
    await expect(row(page, 'Add a pet').locator('.import-status')).toHaveText('changed');
    await expect(row(page, 'List owners').locator('.import-status')).toHaveText('new');

    await row(page, 'Add a pet').getByRole('button', { name: 'Show' }).click();
    await expect(row(page, 'Add a pet').locator('.import-change')).toContainText('Max');

    await dialog(page).getByRole('button', { name: 'Import 2' }).click();
    await expect(dialog(page)).toHaveCount(0);
    await expect(badge).toHaveCount(0);
    await expect(collection(page, name).locator('.sync-icon')).toBeVisible();
  });

  test('the sync icon is drawn at its size', async ({ page }) => {
    const key = unique();
    await openImport(page);
    await dialog(page).getByRole('button', { name: 'URL', exact: true }).click();
    await dialog(page).getByPlaceholder('https://api.example.com/openapi.json').fill(`${STUB}/openapi/${key}`);
    await dialog(page).getByText('Keep in sync').click();
    await dialog(page).getByRole('button', { name: 'Preview' }).click();
    await dialog(page).getByRole('button', { name: 'Import 2' }).click();

    const box = await collection(page, `pets-${key}`).locator('.sync-icon svg').boundingBox();
    expect(box?.width).toBe(12);
    expect(box?.height).toBe(12);
  });
}
