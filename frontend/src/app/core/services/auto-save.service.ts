import { Injectable, InjectionToken, inject } from '@angular/core';
import { Events } from '@wailsio/runtime';
import { AppService } from '../../../../bindings/snap-rq';

/** How long typing must pause before an edit is saved. */
export const AUTO_SAVE_DELAY_MS = 1000;

/** How the backend asks for waiting edits to be saved before it closes, and hears they are. */
export interface CloseSignal {
  onClosing(handler: () => void): void;
  saved(): Promise<void>;
}

export const CLOSE_SIGNAL = new InjectionToken<CloseSignal>('CloseSignal', {
  providedIn: 'root',
  factory: () => ({
    onClosing: (handler) => void Events.On('app:closing', handler),
    saved: () => AppService.Saved(),
  }),
});

type Changes = Record<string, unknown>;
type Save = (changes: Changes) => Promise<unknown>;

interface Item {
  pending: Changes | null;
  save: Save;
  timer: ReturnType<typeof setTimeout> | undefined;
  /** The last save in line; the next one starts when it settles. */
  tail: Promise<unknown>;
  sending: number;
  /** The last save's result, for a flush whose changes an earlier one already took. */
  last: unknown;
}

/**
 * Saves what the user types: once typing pauses for {@link AUTO_SAVE_DELAY_MS},
 * one save at a time per item (e.g. `variable:12`), the newest changes last.
 * Leaving a field, undo and closing the app save whatever is still waiting.
 */
@Injectable({ providedIn: 'root' })
export class AutoSave {
  private readonly items = new Map<string, Item>();
  private readonly close = inject(CLOSE_SIGNAL);

  constructor() {
    // Clicking away from a field, or away from the window, saves it straight away.
    document.addEventListener('focusout', () => void this.flushAll(), true);
    window.addEventListener('blur', () => void this.flushAll());
    // The backend holds a close or quit until this answers.
    this.close.onClosing(() => void this.flushAll().finally(() => this.close.saved()));
  }

  /** Records changes to save once typing pauses; later changes to the same fields win. */
  change<T extends object>(key: string, changes: Partial<T>, save: (changes: Partial<T>) => Promise<unknown>): void {
    const item = this.item(key, save as Save);
    item.pending = { ...item.pending, ...(changes as Changes) };
    clearTimeout(item.timer);
    item.timer = setTimeout(() => {
      item.timer = undefined;
      this.flush(key).catch((err) => console.error('auto-save failed', err));
    }, AUTO_SAVE_DELAY_MS);
  }

  /** Saves changes now, together with any still waiting, and resolves with that save's result. */
  saveNow<T extends object, R>(key: string, changes: Partial<T>, save: (changes: Partial<T>) => Promise<R>): Promise<R> {
    const item = this.item(key, save as Save);
    item.pending = { ...item.pending, ...(changes as Changes) };
    return this.flush(key) as Promise<R>;
  }

  /**
   * Saves what the item has waiting, after any save already on its way. Resolves
   * once everything made so far has landed, with the last save's result.
   */
  flush(key: string): Promise<unknown> {
    const item = this.items.get(key);
    if (!item) return Promise.resolve(undefined);
    clearTimeout(item.timer);
    item.timer = undefined;
    const run = async (): Promise<unknown> => {
      const changes = item.pending;
      if (!changes) return item.last;
      item.pending = null;
      item.sending++;
      try {
        item.last = await item.save(changes);
        return item.last;
      } finally {
        item.sending--;
      }
    };
    const result = item.tail.then(run, run);
    const tail = result.catch(() => undefined);
    item.tail = tail;
    void tail.then(() => {
      if (item.tail === tail && !item.pending && !item.timer) this.items.delete(key);
    });
    return result;
  }

  /** Saves every item's waiting changes; resolves when all have landed or failed. A failed save isn't retried. */
  async flushAll(): Promise<void> {
    await Promise.all([...this.items.keys()].map((key) => this.flush(key).catch(() => undefined)));
  }

  /** Drops an item's waiting changes, e.g. when it is deleted. */
  cancel(key: string): void {
    const item = this.items.get(key);
    if (!item) return;
    clearTimeout(item.timer);
    item.timer = undefined;
    item.pending = null;
  }

  /** Changes waiting for the next save; a save's reply is older than these. */
  pending(key: string): Changes | null {
    return this.items.get(key)?.pending ?? null;
  }

  /** Whether the item has changes waiting or on their way, so a reload would show older text. */
  isUnsaved(key: string): boolean {
    const item = this.items.get(key);
    return !!item && (!!item.pending || item.sending > 0);
  }

  private item(key: string, save: Save): Item {
    let item = this.items.get(key);
    if (!item) {
      item = { pending: null, save, timer: undefined, tail: Promise.resolve(), sending: 0, last: undefined };
      this.items.set(key, item);
    }
    item.save = save;
    return item;
  }
}
