import { expect, test, type Page } from '@playwright/test';
import { createRequest, latestResponseBody, openApp, STUB } from './app';

// Edits are saved once typing pauses. Whatever reads or replaces saved data
// first saves what's still waiting, so it never works from older text.

const unique = () => `${Date.now()}-${Math.floor(Math.random() * 1e6)}`;

/** Creates an environment holding E2E_VALUE = `value`, selects it, and reloads. */
async function seedVariable(page: Page, value: string): Promise<number> {
  const { envId, variableId } = await page.evaluate(async ({ name, value }) => {
    const { commands } = window.snaprq;
    const [project] = await commands.execute<{ id: number }[]>('project.list', {});
    const env = await commands.execute<{ id: number }>('environment.create', { project_id: project.id, name });
    const variable = await commands.execute<{ id: number }>('variable.create', {
      environment_id: env.id,
      key: 'E2E_VALUE',
      value,
    });
    return { envId: env.id, variableId: variable.id };
  }, { name: `autosave ${unique()}`, value });
  // Selected through the workspace, as the picker does: a fresh app selects Default as it starts.
  await page.waitForFunction(() => window.snaprq !== undefined && !window.snaprq.workspace.loading());
  await page.evaluate(async (envId) => {
    const { commands, workspace } = window.snaprq;
    const [project] = await commands.execute<{ id: number }[]>('project.list', {});
    const envs = await commands.execute<{ id: number }[]>('environment.list', { project_id: project.id });
    await workspace.selectEnvironment(envs.find((e) => e.id === envId) as never);
  }, envId);
  await page.waitForFunction((envId) => window.snaprq.workspace.selectedEnvironment()?.id === envId, envId);
  return variableId;
}

function storedValue(page: Page, variableId: number): Promise<string | undefined> {
  return page.evaluate(async (id) => {
    const { commands, workspace } = window.snaprq;
    const vars = await commands.execute<{ id: number; value: string }[]>('variable.list', {
      environment_id: workspace.selectedEnvironment()!.id,
    });
    return vars.find((v) => v.id === id)?.value;
  }, variableId);
}

const valueInput = (page: Page, variableId: number) =>
  page
    .locator('.variables-row')
    .filter({ has: page.locator(`[data-key-of="${variableId}"]`) })
    .locator('.variables-cell--value input');

/** Opens the variables editor and types `text` at the end of a value, leaving the caret there. */
async function typeIntoValue(page: Page, variableId: number, text: string): Promise<void> {
  await page.getByRole('button', { name: 'Edit environment variables' }).click();
  await valueInput(page, variableId).click();
  await page.keyboard.press('End');
  await page.keyboard.type(text);
}

export function autoSaveTests(): void {
  test('a variable is saved once typing pauses, not on every key', async ({ page }) => {
    await openApp(page);
    const id = await seedVariable(page, 'old');
    await typeIntoValue(page, id, '-new');

    await page.waitForTimeout(500);
    expect(await storedValue(page, id)).toBe('old');
    await expect.poll(() => storedValue(page, id), { timeout: 3_000 }).toBe('old-new');
  });

  test('sending straight after typing a variable uses what was typed', async ({ page }) => {
    await openApp(page);
    const run = unique();
    const requestId = await createRequest(page, `${STUB}/echo?autosave=${run}`, 'X-Value: {{E2E_VALUE}}');
    const id = await seedVariable(page, 'old');
    await typeIntoValue(page, id, '-new');

    // Sent while the caret is still in the field, well inside the pause.
    await page.evaluate(async (id) => {
      const { requests, workspace } = window.snaprq;
      await workspace.sendRequest(await requests.getFull(id), new Event('send'));
    }, requestId);
    expect(JSON.parse(await latestResponseBody(page, requestId)).headers['x-value']).toBe('old-new');
  });

  test('undo straight after typing undoes the change before it and keeps the typing', async ({ page }) => {
    await openApp(page);
    const id = await seedVariable(page, 'old');
    // The change undo goes back over: typed edits aren't undo steps.
    await page.evaluate(async () => {
      const { commands, workspace } = window.snaprq;
      await commands.execute('variable.create', {
        environment_id: workspace.selectedEnvironment()!.id,
        key: 'E2E_UNDONE',
        value: '',
      });
    });
    await typeIntoValue(page, id, '-new');

    await page.evaluate(() => window.snaprq.commands.undo());
    await expect(page.locator('.variables-row')).toHaveCount(1);
    expect(await storedValue(page, id)).toBe('old-new');
    await expect(valueInput(page, id)).toHaveValue('old-new');
  });

  test('a reload while typing keeps what was typed on screen', async ({ page }) => {
    await openApp(page);
    const id = await seedVariable(page, 'old');
    await typeIntoValue(page, id, '-new');

    // Another variable is added elsewhere, which reloads the list.
    await page.evaluate(async () => {
      const { commands, workspace } = window.snaprq;
      await commands.execute('variable.create', {
        environment_id: workspace.selectedEnvironment()!.id,
        key: 'E2E_OTHER',
        value: '',
      });
    });
    await expect(page.locator('.variables-row')).toHaveCount(2);
    await expect(valueInput(page, id)).toHaveValue('old-new');
    await expect.poll(() => storedValue(page, id), { timeout: 3_000 }).toBe('old-new');
  });

  test('a script switched away from and back to within the pause keeps what was typed', async ({ page }) => {
    await openApp(page);
    const run = unique();
    const names = [`first ${run}`, `second ${run}`];
    const requestId = await createRequest(page, `${STUB}/ok?scripts=${run}`);
    const ids = await page.evaluate(
      async ({ names, requestId }) => {
        const { commands } = window.snaprq;
        const [project] = await commands.execute<{ id: number }[]>('project.list', {});
        for (const name of names) {
          await commands.execute('script.attach', { request_id: requestId, project_id: project.id, script_name: name });
        }
        const scripts = await commands.execute<{ id: number; name: string }[]>('script.list', { project_id: project.id });
        return names.map((name) => scripts.find((s) => s.name === name)!.id);
      },
      { names, requestId },
    );
    await page.reload();
    await page.waitForFunction(() => window.snaprq !== undefined && !window.snaprq.workspace.loading());
    await page.locator('.sidebar-toolbar').getByRole('button', { name: 'Scripts', exact: true }).click();
    // In the test window the request list overlaps the sidebar's list, so the
    // rows get their clicks directly.
    const open = (name: string) => page.locator(`[data-item-name="${name}"]`).dispatchEvent('click');
    const editor = page.locator('app-script-editor .cm-content');

    await open(names[0]);
    await expect(editor).toBeVisible();
    await editor.click();
    await page.keyboard.type('// typed before switching');
    await open(names[1]);
    await open(names[0]);

    await expect(editor).toContainText('// typed before switching');
    await expect
      .poll(
        () =>
          page.evaluate(
            async (id) => (await window.snaprq.commands.execute<{ content: string }>('script.get', { id })).content,
            ids[0],
          ),
        { timeout: 3_000 },
      )
      .toContain('// typed before switching');
  });
}
