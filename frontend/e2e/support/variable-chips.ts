import { expect, test, type Page } from '@playwright/test';
import { openApp, STUB } from './app';

const NAME = 'fleet-management.v2';

/**
 * Creates an environment of its own holding NAME, and a request using it in
 * its URL, a header and the body; selects the environment.
 */
async function seed(page: Page): Promise<void> {
  // Tests share the app's data, so each gets an environment no other test touches.
  const envName = `chips ${Date.now()}-${Math.floor(Math.random() * 1e6)}`;
  await page.evaluate(
    async ({ url, name, envName }) => {
      const { commands, requests } = window.snaprq;
      const [project] = await commands.execute<{ id: number }[]>('project.list', {});
      const [collection] = await commands.execute<{ id: number }[]>('collection.list', {
        project_id: project.id,
      });
      const env = await commands.execute<{ id: number }>('environment.create', {
        project_id: project.id,
        name: envName,
      });
      await commands.execute('variable.create', { environment_id: env.id, key: name, value: 'fm' });
      await requests.create({
        collection_id: collection.id,
        project_id: project.id,
        name: 'chip request',
        url: `${url}/{{${name}}}`,
        method: 'POST',
        body: `{"team": "{{ ${name} }}"}`,
        body_type: 'json',
        body_form: '',
        request_headers: `X-Team: {{${name}}}`,
        status_code: 0,
        response_id: 0,
      });
    },
    { url: STUB, name: NAME, envName },
  );
  await page.reload();
  await page.waitForFunction(() => window.snaprq !== undefined);
  await page.evaluate(async (envName) => {
    const { commands, workspace } = window.snaprq;
    const [project] = await commands.execute<{ id: number }[]>('project.list', {});
    const envs = await commands.execute<{ id: number; name: string }[]>('environment.list', {
      project_id: project.id,
    });
    workspace.selectedEnvironment.set(envs.find((e) => e.name === envName) as never);
  }, envName);
}

export function variableChipTests(): void {
  test('a variable with - and . in its name shows as a chip in the URL, headers and body', async ({
    page,
  }) => {
    await openApp(page);
    await seed(page);
    await page.getByText('chip request').first().click();

    const chip = (editor: string) => page.locator(`${editor} .variable-chip`);
    await expect(chip('.header-url-editor')).toHaveCount(1);
    await expect(chip('.header-url-editor')).not.toHaveClass(/is-missing/);

    await page.locator('.bottom-tab', { hasText: 'Headers' }).click();
    await expect(chip('app-request-headers-tab')).toHaveCount(1);

    await page.locator('.bottom-tab', { hasText: 'Body' }).click();
    await expect(chip('app-request-body-tab')).toHaveCount(1);
  });

  test('the variables editor refuses a name {{…}} could never fill in', async ({ page }) => {
    await openApp(page);
    await seed(page);
    await page.getByRole('button', { name: 'Edit environment variables' }).click();
    const keys = page.locator('.variables-cell--key input');
    await expect(keys).toHaveCount(1);
    await page.locator('.variable-add-button').click();
    await expect(keys).toHaveCount(2);

    await page.locator('.variables-cell--key input:placeholder-shown').fill('a b');
    const invalid = page.locator('.variables-cell--key input.is-invalid');
    await expect(invalid).toHaveValue('a b');
    await expect(page.locator('.variables-key-error')).toBeVisible();

    await invalid.fill('a-b.c');
    await expect(page.locator('.variables-cell--key input.is-invalid')).toHaveCount(0);
    await expect(page.locator('.variables-key-error')).toHaveCount(0);
  });

  test('the variables editor refuses a name the environment already has', async ({ page }) => {
    await openApp(page);
    await seed(page);
    await page.getByRole('button', { name: 'Edit environment variables' }).click();
    await page.locator('.variable-add-button').click();
    const named = (key: string) =>
      page.evaluate(async (key) => {
        const { commands, workspace } = window.snaprq;
        const vars = await commands.execute<{ key: string }[]>('variable.list', {
          environment_id: workspace.selectedEnvironment()!.id,
        });
        return vars.filter((v) => v.key === key).length;
      }, key);

    await page.locator('.variables-cell--key input:placeholder-shown').fill(NAME);
    await expect(page.locator('.variables-cell--key input.is-invalid')).toHaveValue(NAME);
    await expect(page.locator('.variables-key-error')).toHaveText(
      `A variable named ${NAME} already exists in this environment.`,
    );
    expect(await named(NAME)).toBe(1);

    const free = `free.${Date.now()}`;
    await page.locator('.variables-cell--key input.is-invalid').fill(free);
    await expect(page.locator('.variables-key-error')).toHaveCount(0);
    await expect.poll(() => named(free)).toBe(1);
  });

  test('variables only change order when a column header is clicked', async ({ page }) => {
    await openApp(page);
    await seed(page);
    await page.getByRole('button', { name: 'Edit environment variables' }).click();
    const keys = page.locator('.variables-cell--key input');
    const order = () => keys.evaluateAll((inputs) => inputs.map((i) => (i as HTMLInputElement).value));

    await page.locator('.variable-add-button').click();
    await expect(keys).toHaveCount(2);
    await keys.nth(1).fill('zeta');
    await expect.poll(order).toEqual([NAME, 'zeta']);

    // Sorted by name, then renamed: the row stays where the sort put it.
    await page.locator('.variables-header--key').click();
    await keys.nth(1).fill('alpha');
    await expect.poll(order).toEqual([NAME, 'alpha']);

    // A new variable goes at the end, also while sorted.
    await page.locator('.variable-add-button').click();
    await expect.poll(order).toEqual([NAME, 'alpha', '']);

    // Clicking the header sorts again, with the new names.
    await page.locator('.variables-header--key').click();
    await page.locator('.variables-header--key').click();
    await expect.poll(order).toEqual(['', 'alpha', NAME]);
  });

}
