/*
 * *****************************************************************************
 * Copyright (C) 2026 Thinline Dynamic Solutions
 *
 * Licensed under the GNU GPL v3 (or later). See LICENSE.
 * ****************************************************************************
 */

import { ChangeDetectionStrategy, ChangeDetectorRef, Component, OnInit } from '@angular/core';
import { MatDialog } from '@angular/material/dialog';
import { MatSnackBar } from '@angular/material/snack-bar';
import { RdioScannerAdminService } from '../../admin.service';
import { copyText } from '../../../clipboard.util';
import { SocialPostDialogComponent, SocialPostDialogData } from '../../../social/social-post-dialog.component';
import {
    SocialAdminIncident,
    SocialDestination,
    SocialHistoryItem,
    SocialPostingService,
    SocialSettings,
    socialErrorText,
} from '../../../social/social.service';

interface SystemOption {
    id: number;
    label: string;
}

/** Placeholders a caption template may use. */
const CAPTION_FIELDS = ['title', 'address', 'units', 'system', 'time', 'date', 'number', 'severity', 'updates', 'link'];

/** Admin → Social Posting: connect pages, route systems, auto-post, history. */
@Component({
    selector: 'rdio-scanner-admin-social-posting',
    templateUrl: './social-posting.component.html',
    styleUrls: ['./social-posting.component.scss'],
    changeDetection: ChangeDetectionStrategy.OnPush,
    standalone: false,
})
export class RdioScannerAdminSocialPostingComponent implements OnInit {
    readonly captionFields = CAPTION_FIELDS;

    loading = true;
    settings: SocialSettings | null = null;
    appId = '';
    appSecret = '';
    savingSettings = false;
    connecting = false;
    setupOpen = false;

    destinations: SocialDestination[] = [];
    defaultCaption = '';
    savingId = 0;
    systems: SystemOption[] = [];

    incidents: SocialAdminIncident[] = [];
    history: SocialHistoryItem[] = [];

    constructor(
        private adminService: RdioScannerAdminService,
        private social: SocialPostingService,
        private matDialog: MatDialog,
        private snackBar: MatSnackBar,
        private cdr: ChangeDetectorRef,
    ) {}

    private get headers() {
        return this.adminService.getAuthHeaders();
    }

    ngOnInit(): void {
        this.noticeFromConnect();
        this.adminService.getConfig().then((config) => {
            this.systems = (config.systems || [])
                .map((s: any) => ({ id: Number(s.id ?? s.systemId), label: s.label || `System ${s.systemRef ?? s.id}` }))
                .filter((s: SystemOption) => s.id > 0)
                .sort((a: SystemOption, b: SystemOption) => a.label.localeCompare(b.label));
            this.cdr.markForCheck();
        });
        this.reload();
    }

    /** Facebook sends the admin back to /admin?social=…; say how it went. */
    private noticeFromConnect(): void {
        const params = new URLSearchParams(window.location.search);
        const result = params.get('social');
        if (!result) return;
        if (result === 'connected') {
            const added = Number(params.get('added') || 0);
            const updated = Number(params.get('updated') || 0);
            const parts = [];
            if (added) parts.push(`${added} page${added === 1 ? '' : 's'} added`);
            if (updated) parts.push(`${updated} refreshed`);
            this.snackBar.open(`Facebook connected${parts.length ? ': ' + parts.join(', ') : ''}.`, '', { duration: 5000 });
        } else if (result === 'cancelled') {
            this.snackBar.open('Connect with Facebook was cancelled.', '', { duration: 4000 });
        }
        params.delete('social');
        params.delete('added');
        params.delete('updated');
        const q = params.toString();
        window.history.replaceState(window.history.state, '', window.location.pathname + (q ? `?${q}` : ''));
    }

    reload(): void {
        this.loading = true;
        let pending = 4;
        const done = () => {
            if (--pending === 0) {
                this.loading = false;
            }
            this.cdr.markForCheck();
        };
        this.social.settings(this.headers).subscribe({
            next: (s) => {
                this.settings = s;
                this.appId = s.facebookAppId;
                this.setupOpen = !s.facebookAppId || !s.facebookAppSecretSet;
                done();
            },
            error: (e) => { this.fail(e, 'Could not load social settings.'); done(); },
        });
        this.social.destinations(this.headers).subscribe({
            next: (res) => { this.destinations = res.destinations; this.defaultCaption = res.defaultCaption; done(); },
            error: (e) => { this.fail(e, 'Could not load pages.'); done(); },
        });
        this.loadIncidents(done);
        this.loadHistory(done);
    }

    private loadIncidents(done?: () => void): void {
        this.social.incidents(this.headers).subscribe({
            next: (res) => { this.incidents = res.incidents; done ? done() : this.cdr.markForCheck(); },
            error: () => { done ? done() : this.cdr.markForCheck(); },
        });
    }

    private loadHistory(done?: () => void): void {
        this.social.history(this.headers).subscribe({
            next: (res) => { this.history = res.posts; done ? done() : this.cdr.markForCheck(); },
            error: () => { done ? done() : this.cdr.markForCheck(); },
        });
    }

    private fail(err: any, fallback: string): void {
        this.snackBar.open(socialErrorText(err, fallback), '', { duration: 5000 });
    }

    // ── Facebook app ─────────────────────────────────────────────────────

    saveSettings(): void {
        this.savingSettings = true;
        this.social.saveSettings(this.headers, { facebookAppId: this.appId.trim(), facebookAppSecret: this.appSecret.trim() }).subscribe({
            next: (s) => {
                this.settings = s;
                this.appSecret = '';
                this.savingSettings = false;
                this.snackBar.open('Facebook app saved.', '', { duration: 2500 });
                this.cdr.markForCheck();
            },
            error: (e) => { this.savingSettings = false; this.fail(e, 'Could not save.'); this.cdr.markForCheck(); },
        });
    }

    get appReady(): boolean {
        return !!this.settings?.facebookAppId && !!this.settings?.facebookAppSecretSet;
    }

    connectFacebook(): void {
        this.connecting = true;
        this.social.connectFacebook(this.headers).subscribe({
            next: (res) => { window.location.href = res.url; },
            error: (e) => { this.connecting = false; this.fail(e, 'Could not start Connect with Facebook.'); this.cdr.markForCheck(); },
        });
    }

    async copy(text: string): Promise<void> {
        const ok = await copyText(text);
        this.snackBar.open(ok ? 'Copied' : 'Could not copy', '', { duration: 1500 });
    }

    // ── Pages ────────────────────────────────────────────────────────────

    systemName(id: number): string {
        return this.systems.find((s) => s.id === id)?.label || `System ${id}`;
    }

    saveDestination(d: SocialDestination): void {
        this.savingId = d.id;
        this.social.saveDestination(this.headers, d).subscribe({
            next: (saved) => {
                const i = this.destinations.findIndex((x) => x.id === saved.id);
                if (i >= 0) this.destinations[i] = saved;
                this.destinations = [...this.destinations];
                this.savingId = 0;
                this.snackBar.open(`${saved.label} saved.`, '', { duration: 2000 });
                this.cdr.markForCheck();
            },
            error: (e) => { this.savingId = 0; this.fail(e, 'Could not save the page.'); this.cdr.markForCheck(); },
        });
    }

    removeDestination(d: SocialDestination): void {
        if (!confirm(`Remove ${d.label}? Its post history is removed too. You can connect it again later.`)) return;
        this.social.removeDestination(this.headers, d.id).subscribe({
            next: () => {
                this.destinations = this.destinations.filter((x) => x.id !== d.id);
                this.cdr.markForCheck();
            },
            error: (e) => this.fail(e, 'Could not remove the page.'),
        });
    }

    insertField(d: SocialDestination, field: string): void {
        const base = d.captionTemplate || this.defaultCaption;
        d.captionTemplate = `${base}${base.endsWith(' ') || base.endsWith('\n') || !base ? '' : ' '}{${field}}`;
    }

    // ── Post an incident ─────────────────────────────────────────────────

    post(inc: SocialAdminIncident): void {
        const data: SocialPostDialogData = {
            incidentId: inc.id,
            title: inc.address ? `${inc.title} · ${inc.address}` : inc.title,
            headers: this.headers,
        };
        this.matDialog.open(SocialPostDialogComponent, {
            data, width: '640px', maxWidth: '96vw', panelClass: 'social-post-panel', autoFocus: false,
        }).afterClosed().subscribe((results) => {
            if (results) {
                this.loadIncidents();
                this.loadHistory();
            }
        });
    }

    when(ms: number): string {
        return ms ? new Date(ms).toLocaleString([], { month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit' }) : '';
    }
}
