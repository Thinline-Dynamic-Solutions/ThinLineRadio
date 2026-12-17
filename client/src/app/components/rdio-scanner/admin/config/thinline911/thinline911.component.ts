/*
 * *****************************************************************************
 * Copyright (C) 2026 Thinline Dynamic Solutions
 *
 * Licensed under the GNU GPL v3 (or later). See LICENSE.
 * ****************************************************************************
 */

import { ChangeDetectionStrategy, ChangeDetectorRef, Component, OnDestroy, OnInit } from '@angular/core';
import { HttpClient } from '@angular/common/http';
import { MatSnackBar } from '@angular/material/snack-bar';
import { firstValueFrom } from 'rxjs';
import { RdioScannerT911Place } from '../../../rdio-scanner';
import { RdioScannerAdminService, T911PlaceState } from '../../admin.service';

export interface T911ScannerSend {
  linkId: number;
  agencyId: number;
  agencyName: string;
  linkUrl: string;
  sentAt: number;
  status?: string;
}

export interface T911Connection {
  url: string;
  backups: string[];
  apiKey: string;
  lastSyncAt?: number;
  lastSyncCount?: number;
  scanner: T911ScannerSend[];
  requestStatus?: string;
  requestName?: string;
}

interface T911ToneSetRow {
  systemId: number;
  systemLabel: string;
  talkgroupId: number;
  talkgroupRef: number;
  talkgroupLabel: string;
  toneSetId: string;
  label: string;
  forward: boolean;
  location?: RdioScannerT911Place | null;
}

interface T911Page {
  connection: T911Connection;
  toneSets: T911ToneSetRow[];
}

interface TalkgroupGroup {
  key: string;
  label: string;
  ref: number;
  rows: T911ToneSetRow[];
}

interface SystemGroup {
  id: number;
  label: string;
  talkgroups: TalkgroupGroup[];
  count: number;
}

type Filter = 'all' | 'forwarded' | 'off' | 'needs';
type View = 'tones' | 'scanner';

@Component({
  selector: 'rdio-scanner-admin-thinline911',
  templateUrl: './thinline911.component.html',
  styleUrls: ['./thinline911.component.scss'],
  changeDetection: ChangeDetectionStrategy.OnPush,
  standalone: false,
})
export class RdioScannerAdminThinline911Component implements OnInit, OnDestroy {
  loading = true;
  saving = false;
  syncing = false;
  loadError = '';

  view: View = 'tones';
  connection: T911Connection = { url: '', backups: [], apiKey: '', scanner: [] };
  apiKey = '';
  showKey = false;
  requesting = false;
  private keyPoll: ReturnType<typeof setInterval> | null = null;

  private saved: T911ToneSetRow[] = [];
  private edits = new Map<string, T911ToneSetRow>();
  rows: T911ToneSetRow[] = [];
  groups: SystemGroup[] = [];
  systems: { id: number; label: string }[] = [];

  search = '';
  systemId: number | 'all' = 'all';
  filter: Filter = 'all';
  counts: Record<Filter, number> = { all: 0, forwarded: 0, off: 0, needs: 0 };
  /** Across every system, ignoring search and filters. */
  forwardedMissing = 0;
  forwardedTotal = 0;
  selected = new Set<string>();

  places: T911PlaceState[] = [];
  placesError = '';
  placesLoading = false;

  /** Rows the location panel will change, or null when it is closed. */
  locationFor: string[] | null = null;
  /** Where the open location form is shown: a tone set, a talkgroup, or the bulk bar. */
  locationAnchor = '';
  locState = '';
  locCounty = '';
  locCity = '';

  /** Systems the admin opened. Systems start collapsed. */
  private expandedSystems = new Set<number>();
  /** Systems closed again while a search or filter is showing their tone sets. */
  private collapsedWhileFiltered = new Set<number>();

  constructor(
    private http: HttpClient,
    private adminService: RdioScannerAdminService,
    private snackBar: MatSnackBar,
    private cdr: ChangeDetectorRef,
  ) {}

  ngOnInit(): void {
    void this.load();
  }

  ngOnDestroy(): void {
    this.stopKeyPoll();
  }

  key(row: T911ToneSetRow): string {
    return `${row.talkgroupId}/${row.toneSetId}`;
  }

  async load(): Promise<void> {
    this.loading = true;
    this.cdr.markForCheck();
    try {
      const page = await firstValueFrom(this.http.get<T911Page>('/api/admin/t911', { headers: this.adminService.getAuthHeaders() }));
      this.applyPage(page);
      this.loadError = '';
    } catch (err: any) {
      this.loadError = err?.error?.error || 'Could not load the ThinLine 911 settings.';
    } finally {
      this.loading = false;
      this.cdr.markForCheck();
    }
    void this.loadPlaces();
  }

  private applyPage(page: T911Page): void {
    this.connection = page.connection || { url: '', backups: [], apiKey: '', scanner: [] };
    this.apiKey = this.connection.apiKey || '';
    this.saved = page.toneSets || [];
    this.edits.clear();
    const keys = new Set(this.saved.map(r => this.key(r)));
    this.selected.forEach(k => { if (!keys.has(k)) this.selected.delete(k); });
    const seen = new Map<number, string>();
    this.saved.forEach(r => seen.set(r.systemId, r.systemLabel));
    this.systems = [...seen].map(([id, label]) => ({ id, label }));
    this.refresh();
    this.watchKeyRequest();
  }

  // ── Connection ──────────────────────────────────────────

  get connectionDirty(): boolean {
    return this.apiKey.trim() !== (this.connection.apiKey || '');
  }

  get connected(): boolean {
    return !!this.connection.apiKey;
  }

  get keyPending(): boolean {
    return this.connection.requestStatus === 'pending';
  }

  get keyDenied(): boolean {
    return this.connection.requestStatus === 'denied';
  }

  private watchKeyRequest(): void {
    if (!this.keyPending) {
      this.stopKeyPoll();
      return;
    }
    if (this.keyPoll) return;
    this.keyPoll = setInterval(() => { void this.checkKeyRequest(true); }, 10000);
  }

  private stopKeyPoll(): void {
    if (this.keyPoll) {
      clearInterval(this.keyPoll);
      this.keyPoll = null;
    }
  }

  async requestKey(): Promise<void> {
    this.requesting = true;
    this.cdr.markForCheck();
    try {
      const page = await firstValueFrom(this.http.post<{ connection: T911Connection }>('/api/admin/t911/key-request', {}, { headers: this.adminService.getAuthHeaders() }));
      this.connection = page.connection;
      this.apiKey = this.connection.apiKey || '';
      this.watchKeyRequest();
      this.snackBar.open('Requested. ThinLine 911 will issue the key after it is approved.', 'Close', { duration: 5000 });
    } catch (err: any) {
      this.snackBar.open(err?.error?.error || 'Could not request a key', 'Close', { duration: 5000 });
    } finally {
      this.requesting = false;
      this.cdr.markForCheck();
    }
  }

  async checkKeyRequest(quiet = false): Promise<void> {
    try {
      const page = await firstValueFrom(this.http.put<{ connection: T911Connection }>('/api/admin/t911/key-request', {}, { headers: this.adminService.getAuthHeaders() }));
      const hadKey = !!this.connection.apiKey;
      this.connection = page.connection;
      this.apiKey = this.connection.apiKey || '';
      this.watchKeyRequest();
      if (!hadKey && this.connection.apiKey) {
        this.snackBar.open('Key approved and saved', 'Close', { duration: 4000 });
      } else if (!quiet && this.keyPending) {
        this.snackBar.open('Still waiting for approval', 'Close', { duration: 3000 });
      } else if (this.keyDenied) {
        this.snackBar.open('The key request was not approved', 'Close', { duration: 5000 });
      }
    } catch (err: any) {
      if (!quiet) {
        this.snackBar.open(err?.error?.error || 'Could not check the key request', 'Close', { duration: 5000 });
      }
    } finally {
      this.cdr.markForCheck();
    }
  }

  hostOf(url: string): string {
    try {
      return new URL(url).host;
    } catch {
      return url;
    }
  }

  /** Takes the connection after a scanner link change, or reloads it (keeping unsaved tone set edits). */
  async onScannerChange(connection?: T911Connection): Promise<void> {
    if (!connection) {
      try {
        const page = await firstValueFrom(this.http.get<T911Page>('/api/admin/t911', { headers: this.adminService.getAuthHeaders() }));
        connection = page.connection;
      } catch {
        return;
      }
    }
    this.connection = connection;
    this.cdr.markForCheck();
  }

  get lastSyncText(): string {
    if (!this.connection.lastSyncAt) {
      return 'Not synced from this page yet';
    }
    const n = this.connection.lastSyncCount || 0;
    return `Last synced ${new Date(this.connection.lastSyncAt).toLocaleString()} · ${n} tone set${n === 1 ? '' : 's'}`;
  }

  // ── List ────────────────────────────────────────────────

  get dirtyCount(): number {
    return this.edits.size;
  }

  get unsavedText(): string {
    const parts: string[] = [];
    if (this.dirtyCount) {
      parts.push(`${this.dirtyCount} tone set change${this.dirtyCount === 1 ? '' : 's'}`);
    }
    if (this.connectionDirty) {
      parts.push('the API key');
    }
    return `${parts.join(' and ')} not saved`;
  }

  hasLocation(row: T911ToneSetRow): boolean {
    return !!row.location?.state && !!row.location?.county;
  }

  placeText(row: T911ToneSetRow): string {
    const l = row.location;
    if (!l?.state || !l?.county) {
      return '';
    }
    return [l.city, l.county, l.state].filter(Boolean).join(', ');
  }

  isEdited(row: T911ToneSetRow): boolean {
    return this.edits.has(this.key(row));
  }

  refresh(): void {
    this.rows = this.saved.map(r => this.edits.get(this.key(r)) || r);
    const counts: Record<Filter, number> = { all: 0, forwarded: 0, off: 0, needs: 0 };
    const q = this.search.trim().toLowerCase();
    const shown: T911ToneSetRow[] = [];
    for (const r of this.rows) {
      if (this.systemId !== 'all' && r.systemId !== this.systemId) {
        continue;
      }
      if (q && ![r.label, r.talkgroupLabel, r.systemLabel, String(r.talkgroupRef), this.placeText(r)].some(s => s.toLowerCase().includes(q))) {
        continue;
      }
      counts.all++;
      if (r.forward) {
        counts.forwarded++;
        if (!this.hasLocation(r)) counts.needs++;
      } else {
        counts.off++;
      }
      if (this.matches(r, this.filter)) {
        shown.push(r);
      }
    }
    this.counts = counts;
    this.forwardedMissing = this.rows.filter(r => r.forward && !this.hasLocation(r)).length;
    this.forwardedTotal = this.rows.filter(r => r.forward).length;

    const systems = new Map<number, SystemGroup>();
    for (const r of shown) {
      let sys = systems.get(r.systemId);
      if (!sys) {
        sys = { id: r.systemId, label: r.systemLabel, talkgroups: [], count: 0 };
        systems.set(r.systemId, sys);
      }
      let tg = sys.talkgroups.find(t => t.key === String(r.talkgroupId));
      if (!tg) {
        tg = { key: String(r.talkgroupId), label: r.talkgroupLabel, ref: r.talkgroupRef, rows: [] };
        sys.talkgroups.push(tg);
      }
      tg.rows.push(r);
      sys.count++;
    }
    this.groups = [...systems.values()];
    this.cdr.markForCheck();
  }

  private get filtering(): boolean {
    return !!this.search.trim() || this.filter !== 'all';
  }

  systemOpen(sys: SystemGroup): boolean {
    if (this.filtering) {
      return !this.collapsedWhileFiltered.has(sys.id);
    }
    return this.expandedSystems.has(sys.id);
  }

  toggleSystem(id: number): void {
    if (this.filtering) {
      this.collapsedWhileFiltered.has(id) ? this.collapsedWhileFiltered.delete(id) : this.collapsedWhileFiltered.add(id);
    } else {
      this.expandedSystems.has(id) ? this.expandedSystems.delete(id) : this.expandedSystems.add(id);
    }
    this.cdr.markForCheck();
  }

  onSearch(): void {
    this.collapsedWhileFiltered.clear();
    this.refresh();
  }

  private openSystem(id: number): void {
    this.expandedSystems.add(id);
    this.collapsedWhileFiltered.delete(id);
  }

  needsLocationCount(sys: SystemGroup): number {
    return this.talkgroupRows(sys).filter(r => r.forward && !this.hasLocation(r)).length;
  }

  locationOpenFor(anchor: string): boolean {
    return !!this.locationFor && this.locationAnchor === anchor;
  }

  private matches(r: T911ToneSetRow, f: Filter): boolean {
    switch (f) {
      case 'forwarded': return r.forward;
      case 'off': return !r.forward;
      case 'needs': return r.forward && !this.hasLocation(r);
      default: return true;
    }
  }

  setFilter(f: Filter): void {
    this.filter = f;
    this.collapsedWhileFiltered.clear();
    this.refresh();
  }

  private change(row: T911ToneSetRow, patch: Partial<T911ToneSetRow>): void {
    const k = this.key(row);
    const base = this.saved.find(r => this.key(r) === k)!;
    const next = { ...(this.edits.get(k) || base), ...patch };
    const same = next.forward === base.forward && this.placeText(next) === this.placeText(base);
    if (same) {
      this.edits.delete(k);
    } else {
      this.edits.set(k, next);
    }
  }

  toggleForward(row: T911ToneSetRow): void {
    this.change(row, { forward: !row.forward });
    this.refresh();
  }

  // ── Selection ───────────────────────────────────────────

  get visibleRows(): T911ToneSetRow[] {
    return this.groups.flatMap(s => s.talkgroups.flatMap(t => t.rows));
  }

  isSelected(row: T911ToneSetRow): boolean {
    return this.selected.has(this.key(row));
  }

  toggleRow(row: T911ToneSetRow): void {
    const k = this.key(row);
    this.selected.has(k) ? this.selected.delete(k) : this.selected.add(k);
    this.cdr.markForCheck();
  }

  allSelected(rows: T911ToneSetRow[]): boolean {
    return rows.length > 0 && rows.every(r => this.selected.has(this.key(r)));
  }

  someSelected(rows: T911ToneSetRow[]): boolean {
    return rows.some(r => this.selected.has(this.key(r))) && !this.allSelected(rows);
  }

  toggleRows(rows: T911ToneSetRow[]): void {
    const on = !this.allSelected(rows);
    rows.forEach(r => on ? this.selected.add(this.key(r)) : this.selected.delete(this.key(r)));
    this.cdr.markForCheck();
  }

  talkgroupRows(sys: SystemGroup): T911ToneSetRow[] {
    return sys.talkgroups.flatMap(t => t.rows);
  }

  clearSelection(): void {
    this.selected.clear();
    this.cdr.markForCheck();
  }

  private selectedRows(): T911ToneSetRow[] {
    return this.rows.filter(r => this.selected.has(this.key(r)));
  }

  bulkForward(on: boolean): void {
    this.selectedRows().forEach(r => this.change(r, { forward: on }));
    this.refresh();
  }

  // ── Location panel ──────────────────────────────────────

  async loadPlaces(): Promise<void> {
    if (this.places.length || this.placesLoading) {
      return;
    }
    this.placesLoading = true;
    try {
      this.places = await this.adminService.getT911Places();
      this.placesError = '';
    } catch (err: any) {
      this.placesError = err?.error?.error || 'Could not load the ThinLine 911 list of places.';
    } finally {
      this.placesLoading = false;
      this.cdr.markForCheck();
    }
  }

  openLocation(rows: T911ToneSetRow[], anchor = 'bulk'): void {
    if (!rows.length) {
      return;
    }
    const first = rows[0].location;
    const sameAll = rows.every(r => this.placeText(r) === this.placeText(rows[0]));
    this.locState = sameAll ? first?.state || '' : '';
    this.locCounty = sameAll ? first?.county || '' : '';
    this.locCity = sameAll ? first?.city || '' : '';
    this.locationFor = rows.map(r => this.key(r));
    this.locationAnchor = anchor;
    rows.forEach(r => this.openSystem(r.systemId));
    void this.loadPlaces();
    this.cdr.markForCheck();
    setTimeout(() => document.getElementById('t911-location-form')?.scrollIntoView({ block: 'nearest', behavior: 'smooth' }));
  }

  openLocationForSelected(): void {
    this.openLocation(this.selectedRows(), 'bulk');
  }

  get locCounties(): string[] {
    return this.places.find(s => s.c === this.locState)?.co || [];
  }

  get locCities(): string[] {
    return this.places.find(s => s.c === this.locState)?.ci || [];
  }

  get filteredCities(): string[] {
    const q = this.locCity.trim().toLowerCase();
    if (!q) return [];
    return this.locCities.filter(c => c.toLowerCase().includes(q)).slice(0, 80);
  }

  stateName(code: string): string {
    return this.places.find(s => s.c === code)?.n || code;
  }

  onStateChange(): void {
    if (!this.locCounties.includes(this.locCounty)) {
      this.locCounty = '';
    }
  }

  applyLocation(clear = false): void {
    const keys = new Set(this.locationFor || []);
    const location = clear ? null : { state: this.locState, county: this.locCounty, city: this.locCity.trim() };
    this.rows.filter(r => keys.has(this.key(r))).forEach(r => this.change(r, { location }));
    this.locationFor = null;
    this.locationAnchor = '';
    this.refresh();
  }

  closeLocation(): void {
    this.locationFor = null;
    this.locationAnchor = '';
    this.cdr.markForCheck();
  }

  // ── Save and sync ───────────────────────────────────────

  discard(): void {
    this.edits.clear();
    this.apiKey = this.connection.apiKey || '';
    this.refresh();
  }

  async save(quiet = false): Promise<boolean> {
    const body: any = {
      toneSets: [...this.edits.values()].map(r => ({
        talkgroupId: r.talkgroupId,
        toneSetId: r.toneSetId,
        forward: r.forward,
        location: this.hasLocation(r) ? r.location : null,
      })),
    };
    if (this.connectionDirty) {
      body.apiKey = this.apiKey.trim();
    }
    this.saving = true;
    this.cdr.markForCheck();
    try {
      const page = await firstValueFrom(this.http.put<T911Page>('/api/admin/t911', body, { headers: this.adminService.getAuthHeaders() }));
      this.applyPage(page);
      if (!quiet) {
        this.snackBar.open('Saved', 'Close', { duration: 2500 });
      }
      return true;
    } catch (err: any) {
      this.snackBar.open(err?.error?.error || 'Could not save', 'Close', { duration: 5000 });
      return false;
    } finally {
      this.saving = false;
      this.cdr.markForCheck();
    }
  }

  async sync(): Promise<void> {
    if ((this.dirtyCount || this.connectionDirty) && !(await this.save(true))) {
      return;
    }
    if (!this.connected) {
      this.snackBar.open('Enter this server\'s ThinLine 911 API key first.', 'Close', { duration: 4000 });
      return;
    }
    if (this.forwardedMissing) {
      this.search = '';
      this.systemId = 'all';
      this.setFilter('needs');
      this.snackBar.open(`Pick a location for the ${this.forwardedMissing} forwarded tone set${this.forwardedMissing === 1 ? '' : 's'} shown before syncing.`, 'Close', { duration: 6000 });
      return;
    }
    this.syncing = true;
    this.cdr.markForCheck();
    try {
      const res = await firstValueFrom(this.http.post<{ synced: number; connection: T911Connection }>(
        '/api/admin/t911/sync', {}, { headers: this.adminService.getAuthHeaders() }));
      this.connection = res.connection;
      this.snackBar.open(`Synced ${res.synced} tone set${res.synced === 1 ? '' : 's'} to ThinLine 911`, 'Close', { duration: 4000 });
    } catch (err: any) {
      this.snackBar.open(err?.error?.error || 'Sync failed', 'Close', { duration: 6000 });
    } finally {
      this.syncing = false;
      this.cdr.markForCheck();
    }
  }
}
