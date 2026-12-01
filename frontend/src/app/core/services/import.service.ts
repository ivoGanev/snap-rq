import { Injectable, computed, effect, inject, signal } from '@angular/core';
import { Events } from '@wailsio/runtime';
import * as ImportSync from '../../../../bindings/snap-rq/backend/importsync/service';
import { CommandApiService } from './command.service';
import { CollectionApiService } from './collection.service';
import { RequestApiService } from './request.service';
import { WorkspaceStateService } from './workspace-state.service';

export type SourceKind = 'file' | 'folder' | 'url';

export interface SourceAuth {
  header: string;
  scheme?: string;
  token?: string;
}

/** Where an import reads from. The token is sent with the command and never comes back. */
export interface SourceConfig {
  kind: SourceKind;
  path?: string;
  url?: string;
  auth?: SourceAuth;
}

export type ChangeStatus = 'added' | 'removed' | 'changed' | 'conflict' | 'unchanged';

export interface DiffLine {
  kind: 'same' | 'add' | 'del';
  text: string;
}

/** One field that differs. `before` is the project's value, `after` the source's. */
export interface FieldChange {
  field: string;
  status: ChangeStatus;
  base?: string;
  before: string;
  after: string;
  lines?: DiffLine[];
}

export interface ReviewItem {
  item_id: string;
  method: string;
  name: string;
  url: string;
  status: ChangeStatus;
  fields?: FieldChange[];
}

export interface ReviewCollection {
  name: string;
  exists: boolean;
  items: ReviewItem[];
}

export interface Review {
  source_id: number;
  collections: ReviewCollection[];
}

export interface Warning {
  document?: string;
  message: string;
}

/** The catalog is opaque to the UI: it is handed back to import.apply as it came. */
export interface PreviewResult {
  catalog: unknown;
  format: string;
  warnings: Warning[];
  review: Review;
}

export interface Pick {
  item_id: string;
  fields?: string[];
}

export interface ApplyResult {
  source_id: number;
  collections_created: number;
  requests_created: number;
  requests_updated: number;
}

export interface ExportResult {
  requests_exported: number;
  warnings: Warning[];
}

export interface ImportSource {
  id: number;
  format: string;
  kind: SourceKind;
  location: string;
  has_auth: boolean;
  auto_sync: boolean;
  collection_ids: number[];
  updated_at: number;
}

export interface SyncStatus {
  source_id: number;
  project_id: number;
  changes: number;
  error?: string;
  checked_at: number;
}

/** What the sidebar shows on a collection whose requests came from a source. */
export interface CollectionSync {
  source: ImportSource;
  status: SyncStatus | null;
}

/**
 * The import and export commands, the project's saved sources, and the sync
 * watcher's results, which arrive as 'import:sync' events.
 */
@Injectable({ providedIn: 'root' })
export class ImportApiService {
  private readonly commands = inject(CommandApiService);
  private readonly collectionApi = inject(CollectionApiService);
  private readonly requestApi = inject(RequestApiService);
  private readonly state = inject(WorkspaceStateService);

  readonly sources = signal<ImportSource[]>([]);
  private readonly statuses = signal<SyncStatus[]>([]);

  /** Collection id → its source and last sync result. */
  readonly collectionSync = computed(() => {
    const byId = new Map(this.statuses().map((s) => [s.source_id, s]));
    const out = new Map<number, CollectionSync>();
    for (const source of this.sources()) {
      for (const id of source.collection_ids) {
        out.set(id, { source, status: byId.get(source.id) ?? null });
      }
    }
    return out;
  });

  constructor() {
    Events.On('import:sync', (ev) => this.statuses.set((ev.data as SyncStatus[] | null) ?? []));
    void ImportSync.Statuses()
      .then((s) => this.statuses.set((s as SyncStatus[] | null) ?? []))
      .catch(() => undefined);
    effect(() => {
      const project = this.state.selectedProject();
      if (project) void this.loadSources(project.id);
      else this.sources.set([]);
    });
  }

  async loadSources(projectId: number): Promise<void> {
    try {
      this.sources.set(await this.commands.execute<ImportSource[]>('import.source.list', { project_id: projectId }));
    } catch (err) {
      console.error(err);
    }
  }

  preview(projectId: number, source: SourceConfig | null, sourceId = 0): Promise<PreviewResult> {
    return this.commands.execute<PreviewResult>('import.preview', {
      project_id: projectId,
      source: source ?? undefined,
      source_id: sourceId || undefined,
    });
  }

  /**
   * Applies picks to the previewed catalog. Reloads collections and requests,
   * which a bulk import changes in one go, and asks the watcher to look at the
   * source again so its badge clears.
   */
  async apply(
    projectId: number,
    preview: PreviewResult,
    source: SourceConfig | null,
    picks: Pick[],
    autoSync: boolean,
  ): Promise<ApplyResult> {
    const result = await this.commands.execute<ApplyResult>('import.apply', {
      project_id: projectId,
      catalog: preview.catalog,
      format: preview.format,
      source_id: preview.review.source_id || undefined,
      source: source ?? undefined,
      picks,
      auto_sync: autoSync,
    });
    await Promise.all([
      this.collectionApi.loadForProject(projectId),
      this.requestApi.loadAll(),
      this.loadSources(projectId),
    ]);
    void this.checkNow(result.source_id);
    return result;
  }

  exportProject(projectId: number, version: '3.0' | '3.1', filePath: string, title: string): Promise<ExportResult> {
    return this.commands.execute<ExportResult>('import.export', {
      project_id: projectId,
      format: 'openapi',
      version,
      file_path: filePath,
      title,
    });
  }

  async setAutoSync(projectId: number, sourceId: number, autoSync: boolean): Promise<void> {
    await this.commands.execute('import.source.update', { source_id: sourceId, auto_sync: autoSync });
    await this.loadSources(projectId);
    if (autoSync) void this.checkNow(sourceId);
  }

  async unlink(projectId: number, sourceId: number): Promise<void> {
    await this.commands.execute('import.source.remove', { source_id: sourceId });
    await this.loadSources(projectId);
  }

  async checkNow(sourceId: number): Promise<SyncStatus | null> {
    if (!sourceId) return null;
    try {
      return (await ImportSync.CheckNow(sourceId)) as SyncStatus;
    } catch (err) {
      console.error(err);
      return null;
    }
  }
}
