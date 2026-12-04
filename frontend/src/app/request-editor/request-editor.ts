import { Component, computed, effect, inject, input, signal } from '@angular/core';
import { RequestApiService, type HttpRequest, type HttpRequestSummary } from '../core/services/request.service';
import { FormsModule } from '@angular/forms';
import { Select, type SelectOption } from '../select/select';
import { WorkspaceStateService } from '../core/services/workspace-state.service';

import { FavouriteApiService } from '../core/services/favourite.service';
import { ScriptApiService, type Script } from '../core/services/script.service';
import { RequestBodyEditor, type BodyKind } from '../request-body-editor/request-body-editor';
import { RequestHeadersEditor } from '../request-headers-editor/request-headers-editor';
import { CodeEditor } from '../code-editor/code-editor';

/** Fields saved once typing pauses; the rest (method, body type) save on the spot. */
const TYPED_FIELDS = new Set<keyof HttpRequest>(['name', 'url', 'request_headers', 'body', 'body_form']);

@Component({
  selector: 'app-request-editor',
  imports: [FormsModule, Select, RequestBodyEditor, RequestHeadersEditor, CodeEditor],
  templateUrl: './request-editor.html',
  styleUrl: './request-editor.scss',
})
export class RequestEditor {
  protected readonly methods: SelectOption[] = ['GET', 'POST', 'PUT', 'DELETE', 'PATCH', 'HEAD', 'OPTIONS']
    .map((method) => ({ value: method, label: method }));
  protected readonly state = inject(WorkspaceStateService);
  private readonly requestApi = inject(RequestApiService);
  private readonly favouriteApi = inject(FavouriteApiService);
  private readonly scriptApi = inject(ScriptApiService);

  protected readonly requestScripts = this.scriptApi.requestScripts;
  protected readonly environmentVariables = this.state.environmentVariables;

  readonly showScriptInput = input<boolean>(true);
  readonly draftRequest = signal<HttpRequest | null>(null);
  readonly scriptInputOpen = signal(false);
  readonly newScriptName = signal('');

  readonly bodyEditorType = computed<BodyKind>(() => {
    const type = this.draftRequest()?.body_type;
    if (type === 'form-data' || type === 'text') return type;
    return 'json';
  });

  readonly scriptSuggestions = computed<Script[]>(() => {
    const query = this.newScriptName().trim().toLowerCase();
    const scripts = this.scriptApi.allScripts();
    const selected = this.state.selectedRequest();
    const existing = selected ? new Set(this.requestScripts()[selected.id] ?? []) : new Set<string>();
    if (!query) {
      return scripts.filter((script) => !existing.has(script.name)).slice(0, 6);
    }
    return scripts
      .filter((script) => script.name.toLowerCase().includes(query) && !existing.has(script.name))
      .slice(0, 6);
  });

  constructor() {
    effect(() => {
      const req = this.state.selectedRequest();
      this.draftRequest.set(req ? { ...req } : null);
    });
  }

  async updateRequestField<K extends keyof HttpRequest>(
    field: K,
    value: HttpRequest[K],
  ): Promise<void> {
    const draft = this.draftRequest();
    // The editors also report text they were given, e.g. on selecting another request.
    if (!draft || draft[field] === value) return;

    this.draftRequest.set({ ...draft, [field]: value });
    const changes = { [field]: value } as Partial<HttpRequest>;
    if (TYPED_FIELDS.has(field)) {
      this.requestApi.editFields(draft.id, changes, (saved) => this.showSaved(saved));
      return;
    }
    try {
      this.showSaved(await this.requestApi.saveFields(draft.id, changes));
    } catch (err) {
      console.error(err);
    }
  }

  /** Shows a saved request, keeping what's been typed since over it. */
  private showSaved(saved: HttpRequest): void {
    const shown = { ...saved, ...this.requestApi.unsavedFields(saved.id) };
    if (this.state.selectedRequest()?.id === shown.id) this.state.selectedRequest.set(shown);

    const favList = this.favouriteApi.requests();
    const favIndex = favList.findIndex((r) => r.id === shown.id);
    if (favIndex !== -1) {
      // `saved` carries the collection-scoped membership fields; preserve the
      // favourite-scoped ones so editing a request doesn't reset its colour
      // or position within the favourite collection.
      const existing = favList[favIndex];
      const newFavList = [...favList];
      newFavList[favIndex] = {
        ...shown,
        user_sort_order: existing.user_sort_order,
        user_color: existing.user_color,
      };
      this.favouriteApi.requests.set(newFavList);
    }
  }

  async onBodyTypeChange(type: BodyKind): Promise<void> {
    const draft = this.draftRequest();
    if (!draft) return;

    await this.updateRequestField('body_type', type);
    // Keep body_form so switching back to form-data restores the saved rows.
    if (type === 'form-data' && !draft.body_form) {
      await this.updateRequestField('body_form', '[]');
    }
  }

  openScriptInput(): void {
    this.scriptInputOpen.set(true);
    this.newScriptName.set('');
  }

  closeScriptInput(): void {
    this.scriptInputOpen.set(false);
    this.newScriptName.set('');
  }

  async addScriptToRequest(req: HttpRequest | HttpRequestSummary, scriptName: string): Promise<void> {
    const name = scriptName.trim();
    const project = this.state.selectedProject();
    if (!name || !project) return;

    try {
      await this.scriptApi.attachScript(req.id, project.id, name);
      this.closeScriptInput();
    } catch (err) {
      console.error(err);
    }
  }

  async removeScriptFromRequest(
    req: HttpRequest | HttpRequestSummary,
    scriptName: string,
    event: MouseEvent,
  ): Promise<void> {
    event.stopPropagation();
    try {
      await this.scriptApi.detachScript(req.id, scriptName);
    } catch (err) {
      console.error(err);
    }
  }
}
