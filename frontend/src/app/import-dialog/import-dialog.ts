import { Component, OnInit, computed, inject, input, output, signal } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { Dialogs } from '@wailsio/runtime';
import {
  ImportApiService,
  type ChangeStatus,
  type FieldChange,
  type PreviewResult,
  type ReviewCollection,
  type ReviewItem,
  type SourceConfig,
  type SourceKind,
} from '../core/services/import.service';
import { WorkspaceStateService } from '../core/services/workspace-state.service';
import { ToastService } from '../core/services/toast.service';

type Step = 'source' | 'loading' | 'review' | 'applying';

/** Statuses that can be brought in, and whether they start ticked. */
const PICKABLE: Partial<Record<ChangeStatus, boolean>> = { added: true, changed: true, conflict: false };

const STATUS_ORDER: ChangeStatus[] = ['conflict', 'changed', 'added', 'removed'];

/**
 * Imports from a file, a folder or a URL, or reviews a saved source again:
 * choose the source, preview what importing would do, tick, apply.
 */
@Component({
  selector: 'app-import-dialog',
  imports: [FormsModule],
  templateUrl: './import-dialog.html',
  host: { '(document:keydown.escape)': 'closed.emit()' },
  styleUrl: './import-dialog.scss',
})
export class ImportDialog implements OnInit {
  readonly sourceId = input(0);
  readonly initialAutoSync = input(false);
  readonly closed = output<void>();

  private readonly imports = inject(ImportApiService);
  private readonly state = inject(WorkspaceStateService);
  private readonly toast = inject(ToastService);

  protected readonly step = signal<Step>('source');
  protected readonly error = signal('');

  protected readonly kind = signal<SourceKind>('file');
  protected readonly path = signal('');
  protected readonly url = signal('');
  protected readonly privateUrl = signal(false);
  protected readonly authHeader = signal('Authorization');
  protected readonly authScheme = signal('Bearer');
  protected readonly authToken = signal('');
  protected readonly autoSync = signal(false);

  protected readonly preview = signal<PreviewResult | null>(null);
  private readonly ticked = signal<ReadonlySet<string>>(new Set());
  private readonly expanded = signal<ReadonlySet<string>>(new Set());

  protected readonly collections = computed(() => this.preview()?.review.collections ?? []);
  protected readonly tickedCount = computed(() => this.ticked().size);
  protected readonly canPreview = computed(() =>
    this.kind() === 'url' ? this.url().trim() !== '' : this.path().trim() !== '',
  );

  ngOnInit(): void {
    this.autoSync.set(this.initialAutoSync());
    if (this.sourceId()) void this.runPreview();
  }

  protected setKind(kind: SourceKind): void {
    this.kind.set(kind);
    this.path.set('');
    this.error.set('');
  }

  protected async choosePath(): Promise<void> {
    const folder = this.kind() === 'folder';
    const picked = await Dialogs.OpenFile({
      Title: folder ? 'Choose a folder of specs' : 'Choose a spec file',
      CanChooseDirectories: folder,
      CanChooseFiles: !folder,
      AllowsMultipleSelection: false,
      Filters: folder ? undefined : [{ DisplayName: 'OpenAPI / Swagger', Pattern: '*.json;*.yaml;*.yml' }],
    });
    if (typeof picked === 'string' && picked) this.path.set(picked);
  }

  private sourceConfig(): SourceConfig | null {
    if (this.sourceId()) return null;
    if (this.kind() !== 'url') return { kind: this.kind(), path: this.path().trim() };
    const config: SourceConfig = { kind: 'url', url: this.url().trim() };
    if (this.privateUrl()) {
      config.auth = { header: this.authHeader().trim(), scheme: this.authScheme().trim(), token: this.authToken() };
    }
    return config;
  }

  protected async runPreview(): Promise<void> {
    const project = this.state.selectedProject();
    if (!project) return;
    this.error.set('');
    this.step.set('loading');
    try {
      const result = await this.imports.preview(project.id, this.sourceConfig(), this.sourceId());
      this.preview.set(result);
      const start = new Set<string>();
      for (const col of result.review.collections) {
        for (const item of col.items) {
          if (PICKABLE[item.status]) start.add(item.item_id);
        }
      }
      this.ticked.set(start);
      this.step.set('review');
    } catch (err) {
      this.error.set(errorText(err));
      this.step.set('source');
    }
  }

  protected visibleItems(col: ReviewCollection): ReviewItem[] {
    return col.items
      .filter((i) => i.status !== 'unchanged')
      .sort((a, b) => STATUS_ORDER.indexOf(a.status) - STATUS_ORDER.indexOf(b.status));
  }

  protected unchangedCount(col: ReviewCollection): number {
    return col.items.filter((i) => i.status === 'unchanged').length;
  }

  protected isPickable(item: ReviewItem): boolean {
    return item.status in PICKABLE;
  }

  protected isTicked(item: ReviewItem): boolean {
    return this.ticked().has(item.item_id);
  }

  protected toggle(item: ReviewItem): void {
    const next = new Set(this.ticked());
    if (!next.delete(item.item_id)) next.add(item.item_id);
    this.ticked.set(next);
  }

  protected setAll(on: boolean): void {
    const next = new Set<string>();
    if (on) {
      for (const col of this.collections()) {
        for (const item of col.items) if (this.isPickable(item)) next.add(item.item_id);
      }
    }
    this.ticked.set(next);
  }

  protected isOpen(item: ReviewItem): boolean {
    return this.expanded().has(item.item_id);
  }

  protected toggleOpen(item: ReviewItem): void {
    const next = new Set(this.expanded());
    if (!next.delete(item.item_id)) next.add(item.item_id);
    this.expanded.set(next);
  }

  protected hasLines(field: FieldChange): boolean {
    return (field.lines?.length ?? 0) > 0;
  }

  protected statusLabel(status: ChangeStatus): string {
    switch (status) {
      case 'added':
        return 'new';
      case 'changed':
        return 'changed';
      case 'conflict':
        return 'conflict';
      case 'removed':
        return 'removed from source';
      default:
        return '';
    }
  }

  protected async apply(): Promise<void> {
    const project = this.state.selectedProject();
    const preview = this.preview();
    if (!project || !preview) return;
    this.step.set('applying');
    try {
      const picks = [...this.ticked()].map((item_id) => ({ item_id }));
      const result = await this.imports.apply(project.id, preview, this.sourceConfig(), picks, this.autoSync());
      const parts: string[] = [];
      if (result.requests_created > 0) parts.push(`${result.requests_created} added`);
      if (result.requests_updated > 0) parts.push(`${result.requests_updated} updated`);
      this.toast.show(parts.length > 0 ? `Imported: ${parts.join(', ')}` : 'Nothing to import');
      this.closed.emit();
    } catch (err) {
      this.error.set(errorText(err));
      this.step.set('review');
    }
  }
}

function errorText(err: unknown): string {
  if (err instanceof Error) return err.message;
  if (typeof err === 'string') return err;
  return JSON.stringify(err);
}
