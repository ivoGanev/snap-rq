import { Injectable, inject, signal } from '@angular/core';
import { CommandApiService } from './command.service';
import { ChangeBus } from './change-bus.service';

export interface EnvironmentVariable {
  id: number;
  environment_id: number;
  key: string;
  /** Always empty for a secret: its value never leaves the backend unless revealed. */
  value: string;
  secret: boolean;
  /** Whether the variable has a value (the only thing known about a secret's). */
  has_value: boolean;
}

/** `user` is the order the user drags variables into; `key` is alphabetical. */
export type VariableOrder = 'user' | 'key';

const ORDER_KEY = 'snaprq.variables.order';

/**
 * The app's typed API for environment variables.
 */
@Injectable({ providedIn: 'root' })
export class EnvironmentVariableApiService {
  private readonly commands = inject(CommandApiService);
  private readonly bus = inject(ChangeBus);
  private environmentId: number | null = null;
  // A load sent before a create or reorder can reply after it with the older
  // list, so only the newest load started after them is applied.
  private loadGeneration = 0;

  readonly variables = signal<EnvironmentVariable[]>([]);
  readonly order = signal<VariableOrder>(localStorage.getItem(ORDER_KEY) === 'key' ? 'key' : 'user');

  constructor() {
    this.bus.changesFor('variable').subscribe(() => {
      if (this.environmentId) void this.load(this.environmentId, true);
    });
  }

  async loadForEnvironment(environmentId: number): Promise<void> {
    await this.load(environmentId, false);
  }

  /**
   * In key order, rows sort only when the order is chosen: a reload keeps them
   * where they are on screen, so a renamed key doesn't jump, and puts new ones first.
   */
  private async load(environmentId: number, keepRows: boolean): Promise<void> {
    this.environmentId = environmentId;
    const generation = ++this.loadGeneration;
    const all = await this.commands.execute<EnvironmentVariable[]>('variable.list', {
      environment_id: environmentId,
      order: this.order(),
    });
    if (generation !== this.loadGeneration) return;
    let list = all ?? [];
    if (keepRows && this.order() === 'key') {
      const shown = new Map(this.variables().map((v, i) => [v.id, i]));
      list = [...list].sort((a, b) => (shown.get(a.id) ?? -1) - (shown.get(b.id) ?? -1));
    }
    this.variables.set(list);
  }

  async setOrder(order: VariableOrder): Promise<void> {
    this.order.set(order);
    localStorage.setItem(ORDER_KEY, order);
    if (this.environmentId) await this.loadForEnvironment(this.environmentId);
  }

  /** Saves the user's order: the environment's variable ids, first to last. */
  async reorder(environmentId: number, orderedIds: number[]): Promise<void> {
    this.loadGeneration++;
    await this.commands.execute('variable.reorder', { environment_id: environmentId, ordered_ids: orderedIds });
  }

  /** Adds a plain variable; tick it as secret afterwards to encrypt it. */
  async create(variable: { environment_id: number; key: string; value: string }): Promise<EnvironmentVariable> {
    this.loadGeneration++;
    return this.commands.execute<EnvironmentVariable>('variable.create', variable);
  }

  /**
   * Changes a variable's key and, when `value` is given, its value. Leave the
   * value out to rename a secret without touching it.
   */
  async update(id: number, key: string, value?: string): Promise<EnvironmentVariable> {
    const updated = await this.commands.execute<EnvironmentVariable>('variable.update', { id, key, value });
    this.variables.update(list => list.map(v => (v.id === updated.id ? updated : v)));
    return updated;
  }

  /** Makes a variable secret (encrypting its value) or plain again. */
  async setSecret(id: number, secret: boolean): Promise<EnvironmentVariable> {
    const updated = await this.commands.execute<EnvironmentVariable>('variable.set_secret', { id, secret });
    this.variables.update(list => list.map(v => (v.id === updated.id ? updated : v)));
    return updated;
  }

  /** A secret's value, decrypted, for the reveal button. */
  async reveal(id: number): Promise<string> {
    return this.commands.execute<string>('variable.reveal', { id });
  }

  async delete(id: number): Promise<void> {
    await this.commands.execute('variable.delete', { id });
  }

}
