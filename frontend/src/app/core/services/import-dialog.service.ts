import { Injectable, signal } from '@angular/core';

export interface ImportDialogRequest {
  /** A saved source to review again; 0 starts by choosing a source. */
  sourceId: number;
  autoSync: boolean;
}

/**
 * Opens the import dialog at the app root, so it is centred over the whole
 * window rather than inside the sidebar.
 */
@Injectable({ providedIn: 'root' })
export class ImportDialogService {
  readonly active = signal<ImportDialogRequest | null>(null);

  openNew(): void {
    this.active.set({ sourceId: 0, autoSync: false });
  }

  review(sourceId: number, autoSync: boolean): void {
    this.active.set({ sourceId, autoSync });
  }

  close(): void {
    this.active.set(null);
  }
}
