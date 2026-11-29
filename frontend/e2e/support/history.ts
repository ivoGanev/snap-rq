import { expect, test, type Page } from '@playwright/test';
import { openApp } from './app';

// The History panel: each undoable change in words, newest first, with the
// undone ones above a "Now" line; clicking a change undoes or redoes to it.

const unique = () => `${Date.now()}-${Math.floor(Math.random() * 1e6)}`;

/** Creates a collection, then renames it twice; returns the three names. */
async function seed(page: Page): Promise<[string, string, string]> {
  const names: [string, string, string] = [`c ${unique()}`, `c ${unique()} b`, `c ${unique()} c`];
  await page.evaluate(async (names) => {
    const { commands } = window.snaprq;
    const [project] = await commands.execute<{ id: number }[]>('project.list', {});
    const created = await commands.execute<{ id: number }>('collection.create', { project_id: project.id, name: names[0] });
    await commands.execute('collection.update', { id: created.id, project_id: project.id, name: names[1] });
    await commands.execute('collection.update', { id: created.id, project_id: project.id, name: names[2] });
  }, names);
  return names;
}

async function openHistory(page: Page): Promise<void> {
  await page.getByRole('button', { name: 'History', exact: true }).click();
  await expect(page.getByRole('dialog', { name: 'History' })).toBeVisible();
}

const rows = (page: Page) => page.locator('.history-row');
const summaries = (page: Page) => page.locator('.history-row .history-summary');

export function historyTests(): void {
  test('lists each change in words, newest first, with where it happened', async ({ page }) => {
    await openApp(page);
    const [a, b, c] = await seed(page);
    await openHistory(page);

    await expect(summaries(page).nth(0)).toHaveText(`Renamed collection “${b}” to “${c}”`);
    await expect(summaries(page).nth(1)).toHaveText(`Renamed collection “${a}” to “${b}”`);
    await expect(summaries(page).nth(2)).toHaveText(`Created collection “${a}”`);
    await expect(rows(page).nth(0).locator('.history-place')).toHaveText(c);
    await expect(rows(page).nth(0)).toContainText('just now');
    await expect(page.locator('.history-row', { hasText: '.update' })).toHaveCount(0);

    const icon = await rows(page).nth(0).locator('svg').boundingBox();
    expect(icon?.width).toBe(16);
    expect(icon?.height).toBe(16);
  });

  test('Undo moves the newest change above the Now line, and clicking it redoes it', async ({ page }) => {
    await openApp(page);
    const [, b, c] = await seed(page);
    await openHistory(page);
    const newest = `Renamed collection “${b}” to “${c}”`;
    await expect(page.locator('.history-action').first()).toContainText(newest);

    await page.locator('.history-action').first().click();

    const undone = page.locator('.history-row.is-undone');
    await expect(undone).toHaveCount(1);
    await expect(undone).toContainText(newest);
    await expect(page.locator('.history-message')).toHaveText(`Undone: ${newest}`);
    await expect(page.locator('.toast')).toHaveCount(0);
    await expect(page.locator('.history-action').nth(1)).toContainText(newest);

    await undone.click();
    await expect(page.locator('.history-row.is-undone')).toHaveCount(0);
    await expect(summaries(page).nth(0)).toHaveText(newest);
  });

  test('clicking an older change asks first, then undoes back to it', async ({ page }) => {
    await openApp(page);
    const [a] = await seed(page);
    await openHistory(page);

    await rows(page).nth(1).click();
    await expect(page.getByRole('alertdialog')).toContainText('Undo 2 changes?');
    await page.getByRole('button', { name: 'Undo 2 changes' }).click();

    await expect(page.locator('.history-row.is-undone')).toHaveCount(2);
    await expect(summaries(page).nth(2)).toHaveText(`Created collection “${a}”`);
    await expect(page.locator('.history-message')).toHaveText('Undone: 2 changes');
    const name = await page.evaluate(async (a) => {
      const { commands } = window.snaprq;
      const [project] = await commands.execute<{ id: number }[]>('project.list', {});
      const list = await commands.execute<{ name: string }[]>('collection.list', { project_id: project.id });
      return list.find((c) => c.name === a)?.name ?? null;
    }, a);
    expect(name).toBe(a);
  });

  test('Escape cancels the question, then closes the panel', async ({ page }) => {
    await openApp(page);
    await seed(page);
    await openHistory(page);

    await rows(page).nth(2).click();
    await expect(page.getByRole('alertdialog')).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(page.getByRole('alertdialog')).toHaveCount(0);
    await expect(page.locator('.history-row.is-undone')).toHaveCount(0);

    await page.keyboard.press('Escape');
    await expect(page.getByRole('dialog', { name: 'History' })).toHaveCount(0);
  });
}
