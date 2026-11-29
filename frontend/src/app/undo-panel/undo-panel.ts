import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  HostListener,
  computed,
  inject,
  signal,
} from '@angular/core';
import { NgTemplateOutlet } from '@angular/common';
import { Events } from '@wailsio/runtime';
import { CommandApiService, type StepInfo } from '../core/services/command.service';

type Direction = 'undo' | 'redo';
type Kind = 'add' | 'remove' | 'edit' | 'move' | 'other';

/** A step as listed: `distance` is how many steps from "now" it sits (0 = next). */
interface Row {
  step: StepInfo;
  distance: number;
  kind: Kind;
}

const KINDS: Record<string, Kind> = {
  create: 'add',
  create_many: 'add',
  duplicate: 'add',
  duplicate_many: 'add',
  add_request: 'add',
  attach: 'add',
  restore: 'add',
  delete: 'remove',
  remove_requests: 'remove',
  clear: 'remove',
  detach: 'remove',
  update: 'edit',
  bulk_set: 'edit',
  edit_many: 'edit',
  rename: 'edit',
  set_appearance: 'edit',
  set_color: 'edit',
  reorder: 'move',
  update_order: 'move',
  arrange: 'move',
  move_to_collection: 'move',
  set_requests: 'move',
};

function kindOf(command: string): Kind {
  if (command === 'group.create') return 'move';
  return KINDS[command.split('.')[1] ?? ''] ?? 'other';
}

function plural(n: number, word: string): string {
  return `${n} ${word}${n === 1 ? '' : 's'}`;
}

/**
 * The History panel: every change that can be undone, newest on top, with
 * the changes already undone above a "now" line. Clicking a change undoes
 * (or redoes) back to it, one step at a time.
 */
@Component({
  selector: 'app-undo-panel',
  imports: [NgTemplateOutlet],
  templateUrl: './undo-panel.html',
  styleUrl: './undo-panel.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class UndoPanel {
  protected readonly commands = inject(CommandApiService);

  private readonly undoList = signal<StepInfo[]>([]);
  private readonly redoList = signal<StepInfo[]>([]);
  protected readonly busy = signal(false);
  protected readonly message = signal<string | null>(null);
  protected readonly pending = signal<{ direction: Direction; count: number } | null>(null);
  private readonly now = signal(Date.now());

  /** Farthest redo on top, so the list reads newest to oldest. */
  protected readonly redoRows = computed<Row[]>(() =>
    this.redoList()
      .map((step, distance) => ({ step, distance, kind: kindOf(step.command) }))
      .reverse(),
  );
  protected readonly undoRows = computed<Row[]>(() =>
    this.undoList().map((step, distance) => ({ step, distance, kind: kindOf(step.command) })),
  );
  protected readonly nextUndo = computed(() => this.undoList()[0]?.summary ?? '');
  protected readonly nextRedo = computed(() => this.redoList()[0]?.summary ?? '');
  protected readonly empty = computed(() => this.undoList().length === 0 && this.redoList().length === 0);

  constructor() {
    void this.refresh();
    // command:changed covers commands that change the history without being
    // undoable themselves (delete forever drops steps).
    const offHistory = Events.On('command:history', () => void this.refresh());
    const offChanged = Events.On('command:changed', () => void this.refresh());
    const tick = window.setInterval(() => this.now.set(Date.now()), 30_000);
    inject(DestroyRef).onDestroy(() => {
      offHistory();
      offChanged();
      window.clearInterval(tick);
    });
  }

  @HostListener('document:keydown.escape')
  onEscape(): void {
    if (this.pending()) this.pending.set(null);
    else this.close();
  }

  protected when(at: number): string {
    const seconds = Math.max(0, (this.now() - at) / 1000);
    if (seconds < 45) return 'just now';
    const minutes = Math.round(seconds / 60);
    if (minutes < 60) return `${minutes} min ago`;
    const hours = Math.round(minutes / 60);
    if (hours < 24) return `${hours} h ago`;
    return new Date(at).toLocaleString(undefined, {
      day: 'numeric',
      month: 'short',
      hour: '2-digit',
      minute: '2-digit',
    });
  }

  protected hint(direction: Direction, row: Row): string {
    const { summary } = row.step;
    if (direction === 'undo') {
      return row.distance === 0
        ? `${summary}
Click to undo this change`
        : `${summary}
Click to undo this and the ${plural(row.distance, 'newer change')}`;
    }
    return row.distance === 0
      ? `${summary}
Click to redo this change`
      : `${summary}
Click to redo up to this change (${row.distance + 1} changes)`;
  }

  /** Clicking a row: one step goes straight away, several ask first. */
  protected pick(direction: Direction, row: Row): void {
    const count = row.distance + 1;
    if (count === 1) {
      void this.step(direction, 1);
    } else {
      this.pending.set({ direction, count });
    }
  }

  protected confirm(): void {
    const pending = this.pending();
    this.pending.set(null);
    if (pending) void this.step(pending.direction, pending.count);
  }

  protected cancel(): void {
    this.pending.set(null);
  }

  protected undoOnce(): void {
    void this.step('undo', 1);
  }

  protected redoOnce(): void {
    void this.step('redo', 1);
  }

  close(): void {
    this.commands.closeHistory();
  }

  private async refresh(): Promise<void> {
    try {
      const list = await this.commands.history();
      this.undoList.set(list.undo);
      this.redoList.set(list.redo);
    } catch (err) {
      this.message.set(`Could not load the history: ${String(err)}`);
    }
  }

  private async step(direction: Direction, count: number): Promise<void> {
    if (this.busy()) return;
    this.busy.set(true);
    const skipped: string[] = [];
    let done = 0;
    let last = '';
    try {
      for (; done < count; done++) {
        const result = direction === 'undo' ? await this.commands.undo() : await this.commands.redo();
        skipped.push(...(result.skipped ?? []));
        last = result.label;
      }
    } catch (err) {
      this.message.set(`${direction === 'undo' ? 'Undo' : 'Redo'} stopped: ${String(err)}`);
    } finally {
      this.busy.set(false);
      await this.refresh();
    }
    if (done === count) {
      const done = direction === 'undo' ? 'Undone' : 'Redone';
      const what = count === 1 ? last : plural(count, 'change');
      this.message.set(skipped.length ? `${done}: ${what}. ${skipped.join(' ')}` : `${done}: ${what}`);
    }
  }
}
