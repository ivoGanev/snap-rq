import { expect, test, type Page } from '@playwright/test';
import { openApp } from './app';
import { bottomEdge, heading, layout, middle, press, reopen, row, seedCollection, START, unique } from './request-groups';

// The finer points of groups and the request list: cancelling drags, the
// drag ghost, moves through the sidebar, sorting and searching, where colour
// shows, undo of every group action, and the layout around the list.

const url = (page: Page, name: string) => row(page, name).locator('.spreadsheet-cell--url');

async function selectRows(page: Page, ...names: string[]): Promise<void> {
  await url(page, names[0]).click();
  for (const name of names.slice(1)) await url(page, name).click({ modifiers: ['ControlOrMeta'] });
}

async function pickGroup(page: Page, name: string): Promise<void> {
  await heading(page, name).click({ position: { x: 500, y: 15 } });
  await expect(page.locator('.group-tools-name')).toHaveValue(name);
}

const undo = (page: Page) => page.evaluate(() => window.snaprq.commands.undo());

/** Drags from a point onto a sidebar collection, releasing once the sidebar shows it as the target. */
async function dropOnCollection(page: Page, from: { x: number; y: number }, collection: string): Promise<void> {
  const target = page.locator(`.group-list-item[data-item-kind="collection"][data-item-name="${collection}"]`);
  // Earlier tests leave many collections, so it can sit below the sidebar's fold.
  await target.scrollIntoViewIfNeeded();
  const box = (await target.boundingBox())!;
  await press(page, from, { x: box.x + box.width / 2, y: box.y + box.height / 2 });
  await page.mouse.move(box.x + box.width / 2 + 2, box.y + box.height / 2);
  await expect(target).toHaveClass(/is-drop-target/);
  await page.mouse.up();
}

async function otherCollection(page: Page): Promise<string> {
  const other = `other ${unique()}`;
  await page.evaluate(async (other) => {
    const { commands } = window.snaprq;
    const [project] = await commands.execute<{ id: number }[]>('project.list', {});
    await commands.execute('collection.create', { project_id: project.id, name: other });
  }, other);
  return other;
}

async function openSmartView(page: Page, name: string): Promise<void> {
  await page.locator('.sidebar-toolbar').getByRole('button', { name: 'Smart views', exact: true }).click();
  await page.locator('.smart-view-item', { hasText: name }).click();
}

/** The longest the page goes without drawing a frame in the next 3s. */
function longestFreeze(page: Page): Promise<number> {
  return page.evaluate(
    () =>
      new Promise<number>((resolve) => {
        let last = performance.now();
        let longest = 0;
        const end = last + 3000;
        const tick = (now: number) => {
          longest = Math.max(longest, now - last);
          last = now;
          if (now < end) requestAnimationFrame(tick);
          else resolve(longest);
        };
        requestAnimationFrame(tick);
      }),
  );
}

export function groupDetailsTests(): void {
  test.use({ viewport: { width: 1400, height: 900 } });

  test('Escape cancels a request drag and a group drag', async ({ page }) => {
    await openApp(page);
    const name = await seedCollection(page);
    await reopen(page, name);

    await press(page, await middle(row(page, 'golf')), await bottomEdge(row(page, 'alpha')));
    await expect(page.locator('.reorder-ghost')).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(page.locator('.reorder-ghost')).toHaveCount(0);
    await page.mouse.up();

    await press(page, await middle(heading(page, 'Users')), await bottomEdge(row(page, 'alpha')));
    await page.keyboard.press('Escape');
    await expect(page.locator('.reorder-ghost')).toHaveCount(0);
    await page.mouse.up();

    await page.waitForTimeout(300);
    expect(await layout(page)).toEqual(START);
  });

  test('a drag starts on a sideways move too, as when heading straight for the sidebar', async ({ page }) => {
    await openApp(page);
    const name = await seedCollection(page);
    await reopen(page, name);

    const from = await middle(row(page, 'golf'));
    await press(page, from, { x: from.x - 200, y: from.y });
    await expect(page.locator('.reorder-ghost')).toBeVisible();
    await page.keyboard.press('Escape');
    await page.mouse.up();
  });

  test('the drag ghost shows the method for one request and only a count for several', async ({ page }) => {
    await openApp(page);
    const name = await seedCollection(page);
    await reopen(page, name);
    const ghost = page.locator('.reorder-ghost');

    await url(page, 'golf').click();
    await press(page, await middle(row(page, 'golf')), await bottomEdge(row(page, 'alpha')));
    await expect(ghost.locator('.request-method')).toHaveText('GET');
    await expect(ghost.locator('.reorder-ghost-name')).toHaveText('golf');
    await page.keyboard.press('Escape');
    await page.mouse.up();

    await selectRows(page, 'golf', 'hotel');
    await press(page, await middle(row(page, 'golf')), await bottomEdge(row(page, 'alpha')));
    await expect(ghost.locator('.request-method')).toHaveCount(0);
    await expect(ghost.locator('.reorder-ghost-name')).toHaveText('2 requests');
    await page.keyboard.press('Escape');
    await page.mouse.up();
  });

  test('dragging all of a group’s requests to another collection in the sidebar removes the group', async ({ page }) => {
    await openApp(page);
    const name = await seedCollection(page);
    const other = `other ${unique()}`;
    await page.evaluate(async (other) => {
      const { commands } = window.snaprq;
      const [project] = await commands.execute<{ id: number }[]>('project.list', {});
      await commands.execute('collection.create', { project_id: project.id, name: other });
    }, other);
    await reopen(page, name);

    await selectRows(page, 'echo', 'foxtrot');
    await dropOnCollection(page, await middle(row(page, 'echo')), other);

    await expect.poll(() => layout(page)).not.toContain('# Users');
    expect(await layout(page)).not.toContain('  echo');
  });

  test('a group dragged onto another collection in the sidebar moves whole, and undo brings it back', async ({ page }) => {
    await openApp(page);
    const name = await seedCollection(page);
    const other = await otherCollection(page);
    await reopen(page, name);

    const target = page.locator(`.group-list-item[data-item-kind="collection"][data-item-name="${other}"]`);
    await dropOnCollection(page, await middle(heading(page, 'Users')), other);

    const without = START.filter((r) => !['# Users', '  echo', '  foxtrot'].includes(r));
    await expect.poll(() => layout(page)).toEqual(without);
    await target.dispatchEvent('click');
    await expect.poll(() => layout(page)).toEqual(['# Users', '  echo', '  foxtrot']);

    await undo(page);
    await expect.poll(() => layout(page)).toEqual([]);
    await reopen(page, name);
    expect(await layout(page)).toEqual(START);
  });

  test('several requests dropped on another collection leave together, and undo brings them back', async ({ page }) => {
    await openApp(page);
    const name = await seedCollection(page);
    const other = await otherCollection(page);
    await reopen(page, name);

    // Every list state while they leave: none may have only some of them gone.
    await page.evaluate(() => {
      const seen = new Set<number>();
      (window as unknown as { leaving: Set<number> }).leaving = seen;
      const count = () =>
        [...document.querySelectorAll('.spreadsheet-row .spreadsheet-cell--name')].filter((el) =>
          ['delta', 'golf', 'hotel'].includes(el.textContent?.trim() ?? ''),
        ).length;
      new MutationObserver(() => seen.add(count())).observe(document.querySelector('.spreadsheet-viewport')!, {
        childList: true,
        subtree: true,
      });
    });

    await selectRows(page, 'delta', 'golf', 'hotel');
    await dropOnCollection(page, await middle(row(page, 'golf')), other);

    const without = START.filter((r) => !['delta', 'golf', 'hotel'].includes(r));
    await expect.poll(() => layout(page)).toEqual(without);
    const seen = await page.evaluate(() => [...(window as unknown as { leaving: Set<number> }).leaving]);
    expect(seen.every((n) => n === 0 || n === 3)).toBe(true);

    await undo(page);
    await expect.poll(() => layout(page)).toEqual(START);
  });

  test('Move to collection moves the selection in one undoable step', async ({ page }) => {
    await openApp(page);
    const name = await seedCollection(page);
    const other = await otherCollection(page);
    await reopen(page, name);

    await selectRows(page, 'golf', 'hotel');
    await page.locator('.selection-tools .selection-tool[title^="Move to collection"]').click();
    await page.locator('.move-collection-modal .collection-row', { hasText: other }).click();
    await expect.poll(() => layout(page)).toEqual(START.filter((r) => r !== 'golf' && r !== 'hotel'));

    await undo(page);
    await expect.poll(() => layout(page)).toEqual(START);
  });

  test('Duplicate copies the selection together, selects the copies, and one undo removes them', async ({ page }) => {
    await openApp(page);
    const name = await seedCollection(page);
    await reopen(page, name);
    const copies = ['delta (copy)', 'golf (copy)', 'hotel (copy)'];

    // Every list state while the copies arrive: none may have only some of them.
    await page.evaluate((copies) => {
      const seen = new Set<number>();
      (window as unknown as { arriving: Set<number> }).arriving = seen;
      new MutationObserver(() =>
        seen.add(
          [...document.querySelectorAll('.spreadsheet-row .spreadsheet-cell--name')].filter((el) =>
            copies.includes(el.textContent?.trim() ?? ''),
          ).length,
        ),
      ).observe(document.querySelector('.spreadsheet-viewport')!, { childList: true, subtree: true, characterData: true });
    }, copies);

    await selectRows(page, 'delta', 'golf', 'hotel');
    await page.locator('.selection-tools .selection-tool[title^="Duplicate"]').click();
    await expect.poll(() => layout(page)).toEqual(expect.arrayContaining(copies));
    const seen = await page.evaluate(() => [...(window as unknown as { arriving: Set<number> }).arriving]);
    expect(seen.every((n) => n === 0 || n === 3)).toBe(true);
    await expect
      .poll(() => page.locator('.spreadsheet-row.is-selected .spreadsheet-cell--name').allInnerTexts())
      .toEqual(expect.arrayContaining(copies));
    expect(await page.locator('.spreadsheet-row.is-selected').count()).toBe(3);

    await undo(page);
    await expect.poll(() => layout(page)).toEqual(START);
  });

  test('a column sort orders the requests inside each group and turns off drops in the list', async ({ page }) => {
    await openApp(page);
    const name = await seedCollection(page);
    await reopen(page, name);

    const nameHeader = page.locator('.spreadsheet-header-button', { hasText: 'Name' });
    await nameHeader.click();
    await expect(nameHeader.locator('.sort-indicator')).toHaveText('▲');
    await nameHeader.click();
    await expect(nameHeader.locator('.sort-indicator')).toHaveText('▼');
    const sorted = await layout(page);
    const auth = sorted.indexOf('# Auth');
    expect(sorted.slice(auth, auth + 3)).toEqual(['# Auth', '  charlie', '  bravo']);
    expect(sorted).toContain('# Users');

    await press(page, await middle(row(page, 'golf')), await bottomEdge(row(page, 'charlie')));
    await expect(page.locator('.reorder-drop-line')).toBeHidden();
    await page.mouse.up();
    await page.waitForTimeout(300);
    expect(await layout(page)).toEqual(sorted);
  });

  test('a search shows only the matching requests and their groups, unfolded', async ({ page }) => {
    await openApp(page);
    const name = await seedCollection(page);
    await reopen(page, name);
    await heading(page, 'Auth').locator('.fold-toggle').click();

    await page.evaluate(() => window.snaprq.workspace.requestSearchQuery.set('bravo'));
    await expect.poll(() => layout(page)).toEqual(['# Auth', '  bravo']);
  });

  test('a coloured group shows its colour on its guides and a dot, and only in its collection', async ({ page }) => {
    await openApp(page);
    const name = await seedCollection(page);
    await reopen(page, name);

    await pickGroup(page, 'Users');
    await page.locator('.group-tools .color-dot:not(.color-dot--clear)').nth(1).click();
    await expect(heading(page, 'Users').locator('.group-dot')).toBeVisible();
    await expect(heading(page, 'Auth').locator('.group-dot')).toHaveCount(0);
    await expect(row(page, 'echo')).toHaveClass(/in-coloured-group/);
    await expect(row(page, 'bravo')).not.toHaveClass(/in-coloured-group/);

    await openSmartView(page, 'All requests');
    await expect(page.locator('.spreadsheet-row').first()).toBeVisible();
    await expect(page.locator('.spreadsheet-row.in-coloured-group, .spreadsheet-row.has-color')).toHaveCount(0);
  });

  test('a favourite still colours a single request', async ({ page }) => {
    await openApp(page);
    const fav = `fav ${unique()}`;
    const reqName = `coloured ${unique()}`;
    await page.evaluate(
      async ({ fav, reqName }) => {
        const { commands } = window.snaprq;
        const [project] = await commands.execute<{ id: number }[]>('project.list', {});
        const [collection] = await commands.execute<{ id: number }[]>('collection.list', { project_id: project.id });
        const [created] = await commands.execute<{ id: number }[]>('request.create_many', {
          requests: [{ collection_id: collection.id, name: reqName, url: 'https://example.com', method: 'GET' }],
        });
        const favourite = await commands.execute<{ id: number }>('favourite.create', { project_id: project.id, name: fav });
        await commands.execute('favourite.add_request', { favourite_collection_id: favourite.id, request_id: created.id });
      },
      { fav, reqName },
    );
    await page.reload();
    await page.waitForFunction(() => window.snaprq?.workspace.view() != null);
    await page.locator('.sidebar-toolbar').getByRole('button', { name: 'Favourites', exact: true }).click();
    await page.locator(`.group-list-item[data-item-name="${fav}"]`).dispatchEvent('click');

    await url(page, reqName).click();
    await page.locator('app-request-bottom-drawer .color-dot:not(.color-dot--clear)').first().click();
    await expect(row(page, reqName)).toHaveClass(/has-color/);
  });

  test('undo reverses grouping, renaming, colouring and ungrouping', async ({ page }) => {
    await openApp(page);
    const name = await seedCollection(page);
    await reopen(page, name);

    await url(page, 'golf').click();
    await page.keyboard.press('ControlOrMeta+g');
    await expect.poll(() => layout(page)).toContain('# New group');
    await page.keyboard.press('Escape');
    await undo(page);
    await expect.poll(() => layout(page)).toEqual(START);

    await pickGroup(page, 'Auth');
    await page.locator('.group-tools-name').fill('Login');
    await page.locator('.group-tools-name').press('Enter');
    await expect(heading(page, 'Login')).toBeVisible();
    await undo(page);
    await expect(heading(page, 'Auth')).toBeVisible();

    await pickGroup(page, 'Auth');
    await page.locator('.group-tools .color-dot:not(.color-dot--clear)').first().click();
    await expect(heading(page, 'Auth').locator('.group-dot')).toBeVisible();
    await undo(page);
    await expect(heading(page, 'Auth').locator('.group-dot')).toHaveCount(0);

    await pickGroup(page, 'Auth');
    await page.locator('.group-tools .selection-tool', { hasText: 'Ungroup' }).click();
    await expect.poll(() => layout(page)).not.toContain('# Auth');
    await undo(page);
    await expect.poll(() => layout(page)).toEqual(START);
  });

  test('a favourite’s requests reorder by dragging the whole row', async ({ page }) => {
    await openApp(page);
    const fav = `order ${unique()}`;
    await page.evaluate(async (fav) => {
      const { commands } = window.snaprq;
      const [project] = await commands.execute<{ id: number }[]>('project.list', {});
      const [collection] = await commands.execute<{ id: number }[]>('collection.list', { project_id: project.id });
      const created = await commands.execute<{ id: number }[]>('request.create_many', {
        requests: ['first', 'second', 'third'].map((n) => ({ collection_id: collection.id, name: `${n} ${fav}`, url: 'https://example.com', method: 'GET' })),
      });
      const favourite = await commands.execute<{ id: number }>('favourite.create', { project_id: project.id, name: fav });
      for (const r of created) {
        await commands.execute('favourite.add_request', { favourite_collection_id: favourite.id, request_id: r.id });
      }
    }, fav);
    await page.reload();
    await page.waitForFunction(() => window.snaprq?.workspace.view() != null);
    await page.locator('.sidebar-toolbar').getByRole('button', { name: 'Favourites', exact: true }).click();
    await page.locator(`.group-list-item[data-item-name="${fav}"]`).dispatchEvent('click');
    await expect(row(page, `third ${fav}`)).toBeVisible();

    const top = (await row(page, `first ${fav}`).boundingBox())!;
    await press(page, await middle(row(page, `third ${fav}`)), { x: top.x + 300, y: top.y + 3 });
    await page.mouse.up();
    await expect.poll(() => layout(page)).toEqual([`third ${fav}`, `first ${fav}`, `second ${fav}`]);
  });

  test('the list’s edges: handles stay off the scrollbar, show a thin line, and the headers line up', async ({ page }) => {
    await openApp(page);
    const name = await seedCollection(page);
    await reopen(page, name);

    const viewport = (await page.locator('.spreadsheet-viewport').boundingBox())!;
    const handle = (await page.locator('.resizer--right').boundingBox())!;
    expect(handle.x).toBeGreaterThanOrEqual(viewport.x + viewport.width - 0.5);

    await page.mouse.move(handle.x + handle.width / 2, handle.y + 300);
    await expect
      .poll(() => page.locator('.resizer--right').evaluate((el) => getComputedStyle(el, '::after').width))
      .toBe('1px');

    const sidebarHeader = (await page.locator('.group-list-header').boundingBox())!;
    const toolbar = (await page.locator('.column-header--requests').boundingBox())!;
    expect(sidebarHeader.y).toBe(toolbar.y);
    expect(sidebarHeader.height).toBe(toolbar.height);
  });

  test('a picked group heading looks like a selected request', async ({ page }) => {
    await openApp(page);
    const name = await seedCollection(page);
    await reopen(page, name);
    const look = (el: Element) => {
      const s = getComputedStyle(el);
      return `${s.boxShadow} ${s.backgroundImage}`;
    };

    await url(page, 'alpha').click();
    await page.mouse.move(5, 5);
    const selectedRow = await row(page, 'alpha').evaluate(look);
    await pickGroup(page, 'Auth');
    await expect.poll(() => heading(page, 'Auth').evaluate(look)).toBe(selectedRow);
    await page.mouse.move(5, 5);
    await expect.poll(() => heading(page, 'Auth').evaluate(look)).toBe(selectedRow);
  });

  test('Ungroup on a large group stays quick', async ({ page }) => {
    await openApp(page);
    const name = `large ungroup ${unique()}`;
    const collectionId = await page.evaluate(
      async ({ name, total, grouped }) => {
        const { commands } = window.snaprq;
        const [project] = await commands.execute<{ id: number }[]>('project.list', {});
        const collection = await commands.execute<{ id: number }>('collection.create', { project_id: project.id, name });
        const requests = Array.from({ length: total }, (_, i) => ({
          collection_id: collection.id,
          name: `req ${String(i).padStart(4, '0')}`,
          url: `https://example.com/${i}`,
          method: 'GET',
        }));
        const created = await commands.execute<{ id: number }[]>('request.create_many', { requests });
        await commands.execute('group.create', {
          collection_id: collection.id,
          name: 'Big group',
          request_ids: created.slice(0, grouped).map((r) => r.id),
        });
        return collection.id;
      },
      { name, total: 3000, grouped: 1000 },
    );

    try {
      await page.reload();
      await page.waitForFunction(() => window.snaprq?.workspace.view() != null);
      await page.locator(`.group-list-item[data-item-kind="collection"][data-item-name="${name}"]`).dispatchEvent('click');
      await pickGroup(page, 'Big group');

      const freeze = longestFreeze(page);
      await page.locator('.group-tools .selection-tool', { hasText: 'Ungroup' }).click();
      await expect(heading(page, 'Big group')).toHaveCount(0, { timeout: 20_000 });
      expect(await freeze).toBeLessThan(500);
    } finally {
      await page.evaluate((id) => window.snaprq.commands.execute('collection.delete', { id }), collectionId);
    }
  });

  test('the method column can’t be dragged narrow enough to cut a method badge, inside groups too', async ({ page }) => {
    await openApp(page);
    const name = `methods ${unique()}`;
    await page.evaluate(async (name) => {
      const { commands } = window.snaprq;
      const [project] = await commands.execute<{ id: number }[]>('project.list', {});
      const collection = await commands.execute<{ id: number }>('collection.create', { project_id: project.id, name });
      const created = await commands.execute<{ id: number }[]>('request.create_many', {
        requests: ['OPTIONS', 'DELETE', 'PATCH', 'OPTIONS', 'DELETE'].map((method, i) => ({
          collection_id: collection.id,
          name: `${method.toLowerCase()} ${i}`,
          url: 'https://example.com',
          method,
        })),
      });
      await commands.execute('group.create', { collection_id: collection.id, name: 'Nested', request_ids: created.slice(3).map((r) => r.id) });
    }, name);
    await page.reload();
    await page.waitForFunction(() => window.snaprq?.workspace.view() != null);
    await page.locator(`.group-list-item[data-item-kind="collection"][data-item-name="${name}"]`).dispatchEvent('click');
    await expect(page.locator('.spreadsheet-row.is-nested').first()).toBeVisible();

    const divider = (await page.locator('.column-separator').first().boundingBox())!;
    await page.mouse.move(divider.x + divider.width / 2, divider.y + divider.height / 2);
    await page.mouse.down();
    await page.mouse.move(divider.x - 400, divider.y + divider.height / 2, { steps: 8 });
    await page.mouse.up();

    const cut = await page.evaluate(() =>
      [...document.querySelectorAll('.spreadsheet-row .spreadsheet-cell--method .request-method')]
        .filter(
          (badge) =>
            // Squeezed (its text wider than the badge) or pushed past its cell.
            badge.scrollWidth > badge.clientWidth + 0.5 ||
            badge.getBoundingClientRect().right > badge.parentElement!.getBoundingClientRect().right + 0.5,
        )
        .map((badge) => badge.textContent?.trim()),
    );
    expect(cut).toEqual([]);
  });
}

