/*
 * *****************************************************************************
 * Copyright (C) 2026 Thinline Dynamic Solutions
 *
 * Licensed under the GNU GPL v3 (or later). See LICENSE.
 * ****************************************************************************
 */

import { ChangeDetectionStrategy, ChangeDetectorRef, Component, EventEmitter, Input, OnDestroy, OnInit, Output } from '@angular/core';
import { HttpClient } from '@angular/common/http';
import { FormBuilder, FormGroup, Validators } from '@angular/forms';
import { MatDialog } from '@angular/material/dialog';
import { MatSnackBar } from '@angular/material/snack-bar';
import { RdioScannerAdminService, System } from '../../admin.service';
import { RdioScannerAdminSystemsSelectComponent, SYSTEMS_SELECT_DIALOG_OPTIONS } from '../systems/select/select.component';
import { copyText } from '../../../clipboard.util';
import { T911Connection, T911ScannerSend } from '../thinline911/thinline911.component';

interface LinkScope {
  id: number;
  talkgroups: '*' | number[];
}

interface ShareLinkFeatures {
  liveFeed: boolean;
  replay: boolean;
  channels: boolean;
  settings: boolean;
}

interface ShareLink {
  id: number;
  token: string;
  name: string;
  systemAccess: string;
  delay: number;
  features: ShareLinkFeatures & Record<string, boolean>;
  enabled: boolean;
  expiresAt: number;
  createdAt: number;
  active: boolean;
  listeners: number;
  appOnly: boolean;
  appKey: string;
}

interface T911Agency {
  id: number;
  name: string;
  city: string;
  state: string;
  /** 'none', 'this server', 'pending' or 'other' */
  scanner: string;
  linkHint: string;
}

@Component({
  selector: 'rdio-scanner-admin-share-links',
  templateUrl: './share-links.component.html',
  styleUrls: ['./share-links.component.scss'],
  changeDetection: ChangeDetectionStrategy.OnPush,
  standalone: false,
})
export class RdioScannerAdminShareLinksComponent implements OnInit, OnDestroy {
  /** 'thinline911' shows only ThinLine 911 app links and sends them to agencies. */
  @Input() mode: 'public' | 'thinline911' = 'public';
  @Input() connected = false;
  @Input() sent: T911ScannerSend[] = [];
  /** The new connection, or undefined when the page should reload it. */
  @Output() sentChange = new EventEmitter<T911Connection | undefined>();

  private allLinks: ShareLink[] = [];
  links: ShareLink[] = [];
  hiddenCount = 0;

  agencies: T911Agency[] = [];
  agenciesError = '';
  agenciesLoading = false;
  sendFor: ShareLink | null = null;
  agencyQuery = '';
  agencyPick: T911Agency | null = null;
  sending = false;
  loading = false;
  saving = false;
  editing: ShareLink | null = null;
  showForm = false;
  scope: LinkScope[] = [];
  form: FormGroup;

  private systems: System[] = [];
  private configGroups: any[] = [];
  private configTags: any[] = [];
  private scannerPoll: ReturnType<typeof setInterval> | null = null;

  constructor(
    private http: HttpClient,
    private fb: FormBuilder,
    private adminService: RdioScannerAdminService,
    private matDialog: MatDialog,
    private snackBar: MatSnackBar,
    private cdr: ChangeDetectorRef,
  ) {
    this.form = this.fb.group({
      name: ['', Validators.required],
      delay: [30, [Validators.min(0)]],
      expiresOn: [''],
      enabled: [true],
      appOnly: [false],
      features: this.fb.group({
        liveFeed: [true],
        replay: [false],
        channels: [false],
        settings: [false],
      }),
    });
  }

  ngOnInit(): void {
    this.load();
    this.adminService.getConfig().then(config => {
      this.systems = config.systems || [];
      this.configGroups = config.groups || [];
      this.configTags = config.tags || [];
      this.cdr.markForCheck();
    });
    if (this.forApp) {
      this.refreshScannerSends();
      this.scannerPoll = setInterval(() => this.refreshScannerSends(), 8000);
    }
  }

  ngOnDestroy(): void {
    if (this.scannerPoll) {
      clearInterval(this.scannerPoll);
    }
  }

  private refreshScannerSends(): void {
    if (!this.forApp || !this.connected || !(this.sent || []).some(s => s.status === 'pending')) {
      return;
    }
    this.http.get<{ connection: T911Connection }>('/api/admin/t911/scanner', { headers: this.adminService.getAuthHeaders() }).subscribe({
      next: (res) => this.sentChange.emit(res.connection),
      error: () => undefined,
    });
  }

  get forApp(): boolean {
    return this.mode === 'thinline911';
  }

  linkUrl(link: ShareLink): string {
    return `${window.location.origin}/l/${link.token}`;
  }

  load(): void {
    this.loading = true;
    this.http.get<{ links: ShareLink[] }>('/api/admin/listen-links', { headers: this.adminService.getAuthHeaders() }).subscribe({
      next: (res) => {
        this.allLinks = res.links || [];
        this.links = this.allLinks.filter(l => !!l.appOnly === this.forApp);
        this.hiddenCount = this.allLinks.length - this.links.length;
        this.loading = false;
        this.cdr.markForCheck();
      },
      error: (err) => {
        this.loading = false;
        this.snackBar.open(err.error?.error || 'Could not load share links', 'Close', { duration: 4000 });
        this.cdr.markForCheck();
      },
    });
  }

  startCreate(): void {
    this.editing = null;
    this.scope = [];
    this.form.reset({
      name: '',
      delay: 30,
      expiresOn: '',
      enabled: true,
      appOnly: this.forApp,
      features: { liveFeed: true, replay: false, channels: false, settings: false },
    });
    this.showForm = true;
    this.cdr.markForCheck();
  }

  startEdit(link: ShareLink): void {
    this.editing = link;
    this.scope = this.parseScope(link.systemAccess);
    this.form.reset({
      name: link.name,
      delay: link.delay,
      expiresOn: link.expiresAt ? new Date(link.expiresAt * 1000).toISOString().slice(0, 10) : '',
      enabled: link.enabled,
      appOnly: !!link.appOnly,
      features: {
        liveFeed: link.features?.liveFeed !== false,
        replay: !!link.features?.replay,
        channels: !!link.features?.channels,
        settings: !!link.features?.settings,
      },
    });
    this.showForm = true;
    this.cdr.markForCheck();
  }

  cancel(): void {
    this.showForm = false;
    this.editing = null;
    this.cdr.markForCheck();
  }

  get scopeSummary(): string {
    return this.summarize(this.scope);
  }

  linkScopeSummary(link: ShareLink): string {
    return this.summarize(this.parseScope(link.systemAccess));
  }

  pickChannels(): void {
    const rootForm = this.fb.group({
      groups: this.fb.array(this.configGroups.map((g: any) => this.adminService.newGroupForm(g))),
      tags: this.fb.array(this.configTags.map((t: any) => this.adminService.newTagForm(t))),
      systems: this.fb.array(this.systems.map((s: any) => this.adminService.newSystemForm(s, true, true))),
      access: this.fb.group({ systems: [this.scope] }),
    });
    const ref = this.matDialog.open(RdioScannerAdminSystemsSelectComponent, {
      ...SYSTEMS_SELECT_DIALOG_OPTIONS,
      data: { access: rootForm.get('access') as FormGroup, rawSystems: this.systems },
    });
    ref.afterClosed().subscribe((data) => {
      if (data === null || data === undefined) {
        return;
      }
      if (data === '*') {
        this.scope = this.systems.map((s: any) => ({ id: s.systemRef ?? s.id, talkgroups: '*' as const }));
      } else if (Array.isArray(data)) {
        this.scope = data;
      }
      this.cdr.markForCheck();
    });
  }

  save(): void {
    if (this.form.invalid) {
      this.form.markAllAsTouched();
      return;
    }
    if (!this.scope.length) {
      this.snackBar.open('Pick at least one channel for this link', 'Close', { duration: 3000 });
      return;
    }
    const v = this.form.value;
    const expiresAt = v.expiresOn ? Math.floor(new Date(`${v.expiresOn}T23:59:59`).getTime() / 1000) : 0;
    const body = {
      name: (v.name || '').trim(),
      systemAccess: JSON.stringify(this.scope),
      delay: Math.max(0, Number(v.delay) || 0),
      expiresAt,
      enabled: !!v.enabled,
      appOnly: this.forApp,
      features: {
        liveFeed: !!v.features.liveFeed,
        replay: !!v.features.replay,
        channels: !!v.features.channels,
        settings: !!v.features.settings,
        alerts: false, transcripts: false, stats: false, map: false, alertsSideRail: false,
      },
    };
    const headers = this.adminService.getAuthHeaders();
    const req = this.editing
      ? this.http.put<ShareLink>(`/api/admin/listen-links/${this.editing.id}`, body, { headers })
      : this.http.post<ShareLink>('/api/admin/listen-links', body, { headers });
    this.saving = true;
    req.subscribe({
      next: (link) => {
        this.saving = false;
        this.showForm = false;
        const created = !this.editing;
        this.editing = null;
        this.load();
        if (created && this.forApp) {
          this.openSend(link);
        } else if (created) {
          this.copy(link);
        }
        this.cdr.markForCheck();
      },
      error: (err) => {
        this.saving = false;
        this.snackBar.open(err.error?.error || 'Could not save the link', 'Close', { duration: 4000 });
        this.cdr.markForCheck();
      },
    });
  }

  toggleEnabled(link: ShareLink): void {
    const body = {
      name: link.name,
      systemAccess: link.systemAccess,
      delay: link.delay,
      expiresAt: link.expiresAt,
      enabled: !link.enabled,
    };
    this.http.put(`/api/admin/listen-links/${link.id}`, body, { headers: this.adminService.getAuthHeaders() }).subscribe({
      next: () => this.load(),
      error: (err) => this.snackBar.open(err.error?.error || 'Could not update the link', 'Close', { duration: 4000 }),
    });
  }

  /** Makes a new app key; this server sends it to the agencies that have the link. */
  newAppKey(link: ShareLink): void {
    const n = this.sentTo(link).length;
    const msg = n
      ? `Make a new app key for "${link.name}"? It's sent to ThinLine 911 for the ${n} agenc${n === 1 ? 'y' : 'ies'} using this link. Anyone listening reconnects.`
      : `Make a new app key for "${link.name}"?`;
    if (!confirm(msg)) {
      return;
    }
    const body = { name: link.name, systemAccess: link.systemAccess, delay: link.delay, expiresAt: link.expiresAt, newAppKey: true };
    this.http.put<ShareLink>(`/api/admin/listen-links/${link.id}`, body, { headers: this.adminService.getAuthHeaders() }).subscribe({
      next: (updated) => {
        if (this.editing?.id === link.id) {
          this.editing = updated;
        }
        this.load();
      },
      error: (err) => this.snackBar.open(err.error?.error || 'Could not make a new key', 'Close', { duration: 4000 }),
    });
  }

  async copyAppKey(link: ShareLink): Promise<void> {
    const ok = await copyText(link.appKey);
    this.snackBar.open(ok ? 'App key copied' : 'Select the key and copy it manually', 'Close', { duration: ok ? 2500 : 6000 });
  }

  remove(link: ShareLink): void {
    const n = this.sentTo(link).length;
    const also = n ? ` It's also taken off the Scanner tab of ${n} agenc${n === 1 ? 'y' : 'ies'} in ThinLine 911.` : '';
    if (!confirm(`Delete "${link.name}"? Anyone listening on it is disconnected and the link stops working.${also}`)) {
      return;
    }
    this.http.delete(`/api/admin/listen-links/${link.id}`, { headers: this.adminService.getAuthHeaders() }).subscribe({
      next: () => {
        this.load();
        if (n) {
          this.sentChange.emit(undefined);
        }
      },
      error: (err) => this.snackBar.open(err.error?.error || 'Could not delete the link', 'Close', { duration: 4000 }),
    });
  }

  async copy(link: ShareLink): Promise<void> {
    const url = this.linkUrl(link);
    if (await copyText(url)) {
      this.snackBar.open('Link copied', 'Close', { duration: 2500 });
      return;
    }
    // Pressing Copy is a fresh click, which browsers allow even when the
    // automatic copy after creating a link was refused.
    this.snackBar.open(url, 'Copy', { duration: 20000 }).onAction().subscribe(async () => {
      const ok = await copyText(url);
      this.snackBar.open(ok ? 'Link copied' : 'Select the link and copy it manually', 'Close', { duration: ok ? 2500 : 6000 });
    });
  }

  // ── ThinLine 911 agencies ───────────────────────────────

  sentTo(link: ShareLink): T911ScannerSend[] {
    return (this.sent || []).filter(s => s.linkId === link.id);
  }

  openSend(link: ShareLink): void {
    if (!this.connected) {
      this.snackBar.open('Enter this server\'s ThinLine 911 API key at the top of the page first.', 'Close', { duration: 5000 });
      return;
    }
    this.sendFor = link;
    this.agencyQuery = '';
    this.agencyPick = null;
    this.loadAgencies();
    this.cdr.markForCheck();
  }

  closeSend(): void {
    this.sendFor = null;
    this.cdr.markForCheck();
  }

  loadAgencies(): void {
    this.agenciesLoading = true;
    this.agenciesError = '';
    this.http.get<{ agencies: T911Agency[] }>('/api/admin/t911/agencies', { headers: this.adminService.getAuthHeaders() }).subscribe({
      next: (res) => {
        this.agencies = (res.agencies || []).sort((a, b) => a.name.localeCompare(b.name));
        this.agenciesLoading = false;
        this.cdr.markForCheck();
      },
      error: (err) => {
        this.agenciesError = err.error?.error || 'Could not load agencies from ThinLine 911.';
        this.agenciesLoading = false;
        this.cdr.markForCheck();
      },
    });
  }

  get filteredAgencies(): T911Agency[] {
    const q = this.agencyQuery.trim().toLowerCase();
    return q ? this.agencies.filter(a => this.agencyText(a).toLowerCase().includes(q)) : this.agencies;
  }

  agencyText(a: T911Agency | null): string {
    if (!a) {
      return '';
    }
    const where = [a.city, a.state].filter(Boolean).join(', ');
    return where ? `${a.name} (${where})` : a.name;
  }

  agencyNote(a: T911Agency): string {
    const current = this.sent.find(s => s.agencyId === a.id);
    if (current) {
      const link = this.allLinks.find(l => l.id === current.linkId);
      return `Has ${link ? `"${link.name}"` : 'a link'} from this server`;
    }
    if (a.scanner === 'pending') {
      return 'Waiting for ThinLine 911 staff to approve';
    }
    if (a.scanner === 'this server') {
      return 'Has a link from this server';
    }
    if (a.scanner === 'other') {
      return 'Already has a scanner link from somewhere else';
    }
    return '';
  }

  pickAgency(a: T911Agency): void {
    this.agencyPick = a;
    this.agencyQuery = this.agencyText(a);
    this.cdr.markForCheck();
  }

  send(): void {
    const link = this.sendFor;
    const agency = this.agencyPick;
    if (!link || !agency) {
      return;
    }
    if (agency.scanner !== 'none' && !confirm(`${agency.name} already has a scanner link. Replace it with "${link.name}"?`)) {
      return;
    }
    this.sending = true;
    const body = { linkId: link.id, agencyId: agency.id, agencyName: agency.name, origin: window.location.origin };
    this.http.post<{ connection: T911Connection }>('/api/admin/t911/scanner', body, { headers: this.adminService.getAuthHeaders() }).subscribe({
      next: (res) => {
        this.sending = false;
        this.sendFor = null;
        this.sentChange.emit(res.connection);
        const pending = (res.connection?.scanner || []).some(s => s.agencyId === agency.id && s.status === 'pending');
        this.snackBar.open(pending
          ? `Waiting for ThinLine 911 staff to approve "${link.name}" for ${agency.name}`
          : `${agency.name} can now listen to "${link.name}" in the ThinLine 911 app`, 'Close', { duration: 5000 });
        this.cdr.markForCheck();
      },
      error: (err) => {
        this.sending = false;
        this.snackBar.open(err.error?.error || 'Could not send the link to ThinLine 911', 'Close', { duration: 6000 });
        this.cdr.markForCheck();
      },
    });
  }

  unsend(s: T911ScannerSend): void {
    const waiting = s.status === 'pending';
    if (!confirm(waiting
      ? `Cancel the request to send this scanner link to ${s.agencyName || 'the agency'}?`
      : `Take this scanner link off ${s.agencyName || 'the agency'} in ThinLine 911? Their Scanner tab turns off.`)) {
      return;
    }
    this.http.delete<{ connection: T911Connection }>(`/api/admin/t911/scanner?agencyId=${s.agencyId}`, { headers: this.adminService.getAuthHeaders() }).subscribe({
      next: (res) => {
        this.sentChange.emit(res.connection);
        this.snackBar.open(`Removed from ${s.agencyName || 'the agency'}`, 'Close', { duration: 3000 });
      },
      error: (err) => this.snackBar.open(err.error?.error || 'Could not remove the link', 'Close', { duration: 6000 }),
    });
  }

  statusLabel(link: ShareLink): string {
    if (!link.enabled) {
      return 'Off';
    }
    return link.active ? 'Live' : 'Expired';
  }

  private parseScope(raw: string): LinkScope[] {
    try {
      const parsed = JSON.parse(raw || '[]');
      if (!Array.isArray(parsed)) {
        return [];
      }
      return parsed.map((s: any) => (typeof s === 'object' && s !== null ? s : { id: s, talkgroups: '*' }));
    } catch {
      return [];
    }
  }

  private summarize(scope: LinkScope[]): string {
    if (!scope.length) {
      return 'No channels picked';
    }
    const labelFor = (id: number) => {
      const sys: any = this.systems.find((s: any) => (s.systemRef ?? s.id) === id || s.id === id);
      return sys?.label || `System ${id}`;
    };
    return scope
      .map(s => s.talkgroups === '*'
        ? `${labelFor(s.id)} (all)`
        : `${labelFor(s.id)} (${s.talkgroups.length} talkgroup${s.talkgroups.length === 1 ? '' : 's'})`)
      .join(', ');
  }
}
