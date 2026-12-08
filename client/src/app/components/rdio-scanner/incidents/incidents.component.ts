/*
 * Copyright (C) 2025 Thinline Dynamic Solutions
 */

import {
    AfterViewChecked,
    ChangeDetectionStrategy,
    ChangeDetectorRef,
    Component,
    ElementRef,
    NgZone,
    OnDestroy,
    OnInit,
    ViewChild,
} from '@angular/core';
import { HttpHeaders } from '@angular/common/http';
import { MatDialog } from '@angular/material/dialog';
import { MatSnackBar } from '@angular/material/snack-bar';
import * as L from 'leaflet';
import { Subscription, timer } from 'rxjs';
import packageInfo from '../../../../../package.json';
import { copyText } from '../clipboard.util';
import { IncidentMapBridgeService, OpenIncidentRequest } from '../incident-map/incident-map-bridge.service';
import { BASEMAP_ATTRIBUTION, basemapTileUrl } from '../mapping/basemap';
import { RdioScannerIncidentGroup } from '../rdio-scanner';
import { RdioScannerService } from '../rdio-scanner.service';
import { SocialPostDialogComponent, SocialPostDialogData } from '../social/social-post-dialog.component';
import { IncidentGroupCall, IncidentGroupDetail, IncidentGroupsService } from './incidents.service';

const TILE_CACHE_BUST = packageInfo.version;
const FEED_HOURS = 24;

type FeedFilter = 'all' | 'active' | 'fire_ems' | 'police';

interface KindInfo {
    label: string;
    icon: string;
}

const KINDS: Record<string, KindInfo> = {
    shots: { label: 'Shots fired', icon: 'my_location' },
    fire: { label: 'Fire', icon: 'local_fire_department' },
    crash: { label: 'Crash', icon: 'car_crash' },
    ems: { label: 'EMS', icon: 'medical_services' },
    police: { label: 'Police', icon: 'local_police' },
};

const PIN_QUALITY: Record<string, { label: string; hint: string }> = {
    exact: { label: 'Exact', hint: 'Pinned at the house number' },
    road: { label: 'Road', hint: 'Pinned on the right road' },
    approx: { label: 'Approx.', hint: 'Somewhere in the coverage area' },
};

@Component({
    selector: 'rdio-scanner-incidents',
    templateUrl: './incidents.component.html',
    styleUrls: ['./incidents.component.scss'],
    changeDetection: ChangeDetectionStrategy.OnPush,
    standalone: false,
})
export class RdioScannerIncidentsComponent implements OnInit, OnDestroy, AfterViewChecked {
    @ViewChild('detailMap') detailMapEl?: ElementRef<HTMLDivElement>;
    @ViewChild('scroller') scrollerEl?: ElementRef<HTMLDivElement>;

    /** Feed scroll position, restored when leaving the detail page. */
    private feedScrollTop = 0;

    incidents: RdioScannerIncidentGroup[] = [];
    loading = true;
    error = '';
    filter: FeedFilter = 'all';
    readonly filters: { id: FeedFilter; label: string }[] = [
        { id: 'all', label: 'All' },
        { id: 'active', label: 'Active' },
        { id: 'fire_ems', label: 'Fire & EMS' },
        { id: 'police', label: 'Police' },
    ];

    /** Open "Updates" timelines in the feed, by incident id. */
    expanded = new Map<number, IncidentGroupCall[] | null>();

    /** Detail page; null shows the feed. */
    detail: IncidentGroupDetail | null = null;
    detailLoading = false;

    now = Date.now();

    private map: L.Map | null = null;
    private mapFor = 0;
    private eventSub?: Subscription;
    private clockSub?: Subscription;
    private pollSub?: Subscription;
    private openSub?: Subscription;

    constructor(
        private service: IncidentGroupsService,
        private rdioScannerService: RdioScannerService,
        private mapBridge: IncidentMapBridgeService,
        private snackBar: MatSnackBar,
        private matDialog: MatDialog,
        private cdr: ChangeDetectorRef,
        private ngZone: NgZone,
    ) {}

    ngOnInit(): void {
        this.refresh();
        this.eventSub = this.rdioScannerService.event.subscribe((event) => {
            if (event.incidentGroup?.incident) {
                this.applyPush(event.incidentGroup.incident);
            }
            // Talkgroups were turned on or off: the feed follows them.
            if (event.map) {
                this.cdr.markForCheck();
            }
        });
        // Status (active -> closed) and "x min ago" move with the clock.
        this.clockSub = timer(30000, 30000).subscribe(() => {
            this.now = Date.now();
            this.cdr.markForCheck();
        });
        // Catch up on anything a dropped socket missed.
        this.pollSub = timer(120000, 120000).subscribe(() => this.refresh(true));
        // A map pin was clicked: open its incident.
        const pending = this.mapBridge.takePendingIncident();
        if (pending) {
            this.openRequested(pending);
        }
        this.openSub = this.mapBridge.openIncident$.subscribe((req) => {
            this.mapBridge.takePendingIncident();
            this.openRequested(req);
        });
    }

    private openRequested(req: OpenIncidentRequest): void {
        if (req.incidentGroupId) {
            this.openDetail(req.incidentGroupId);
            return;
        }
        if (!req.callId) {
            return;
        }
        this.service.byCall(this.pin, req.callId).subscribe({
            next: (res) => res?.id && this.openDetail(res.id),
            error: () => {
                this.snackBar.open('That call is not part of an incident yet.', '', { duration: 3000 });
            },
        });
    }

    ngOnDestroy(): void {
        this.eventSub?.unsubscribe();
        this.clockSub?.unsubscribe();
        this.pollSub?.unsubscribe();
        this.openSub?.unsubscribe();
        clearTimeout(this.refreshTimer);
        this.destroyMap();
    }

    ngAfterViewChecked(): void {
        if (this.detail && this.detailMapEl && this.mapFor !== this.detail.incident.id) {
            this.buildMap();
        }
    }

    // ── Data ────────────────────────────────────────────────────────────────

    private get pin(): string | undefined {
        return this.rdioScannerService.readPin() || undefined;
    }

    refresh(quiet = false): void {
        if (!quiet) {
            this.loading = true;
        }
        const since = Date.now() - FEED_HOURS * 3600 * 1000;
        this.service.list(this.pin, since).subscribe({
            next: (res) => {
                this.incidents = res?.incidents || [];
                this.loading = false;
                this.error = '';
                this.now = Date.now();
                this.cdr.markForCheck();
            },
            error: (err) => {
                this.loading = false;
                this.error = err?.status === 401 ? 'Sign in to see incidents.' : 'Could not load incidents.';
                this.cdr.markForCheck();
            },
        });
    }

    /** New incidents go on top; changed ones are redrawn in place. */
    private applyPush(inc: RdioScannerIncidentGroup): void {
        const i = this.incidents.findIndex((x) => x.id === inc.id);
        if (i >= 0) {
            // Pushes carry no per-listener history count; keep the one we have.
            const merged = { ...inc, priorCount: inc.priorCount ?? this.incidents[i].priorCount };
            this.incidents = [...this.incidents.slice(0, i), merged, ...this.incidents.slice(i + 1)];
            if (this.expanded.has(inc.id)) {
                this.loadTimeline(inc.id);
            }
        } else {
            this.incidents = [inc, ...this.incidents].sort((a, b) => b.startedAt - a.startedAt);
            // A new incident may have history at its address: fetch the feed for its "N prior".
            if (inc.address) {
                this.scheduleQuietRefresh();
            }
        }
        if (this.detail?.incident.id === inc.id) {
            this.openDetail(inc.id, true);
        }
        this.now = Date.now();
        this.cdr.markForCheck();
    }

    private refreshTimer: ReturnType<typeof setTimeout> | undefined;

    /** One quiet feed refresh shortly after a burst of new incidents. */
    private scheduleQuietRefresh(): void {
        clearTimeout(this.refreshTimer);
        this.refreshTimer = setTimeout(() => this.refresh(true), 1500);
    }

    /** Incidents with traffic on at least one talkgroup the listener has turned on. */
    private get enabledIncidents(): RdioScannerIncidentGroup[] {
        const map = this.rdioScannerService.getSelectedLivefeedMap();
        if (!map || !Object.keys(map).length) {
            return this.incidents; // selection not loaded yet
        }
        // The selection is keyed by radio ids (system and talkgroup refs).
        return this.incidents.filter((inc) => {
            if (!inc.systemRef || !inc.talkgroupRefs?.length) {
                return true; // older server: nothing to filter by
            }
            const sys = map[inc.systemRef];
            return !!sys && inc.talkgroupRefs.some((tg) => !!sys[tg]?.active);
        });
    }

    get visibleIncidents(): RdioScannerIncidentGroup[] {
        const incidents = this.enabledIncidents;
        switch (this.filter) {
            case 'active':
                return incidents.filter((i) => this.isActive(i));
            case 'fire_ems':
                return incidents.filter((i) => i.side === 'fire_ems');
            case 'police':
                return incidents.filter((i) => i.side === 'police');
        }
        return incidents;
    }

    get activeCount(): number {
        return this.enabledIncidents.filter((i) => this.isActive(i)).length;
    }

    /** There are incidents, but none on a talkgroup the listener has turned on. */
    get allHiddenByTalkgroups(): boolean {
        return this.incidents.length > 0 && this.enabledIncidents.length === 0;
    }

    setFilter(f: FeedFilter): void {
        this.filter = f;
        this.cdr.markForCheck();
    }

    toggleUpdates(inc: RdioScannerIncidentGroup): void {
        if (this.expanded.has(inc.id)) {
            this.expanded.delete(inc.id);
        } else {
            this.expanded.set(inc.id, null);
            this.loadTimeline(inc.id);
        }
        this.cdr.markForCheck();
    }

    private loadTimeline(id: number): void {
        this.service.detail(this.pin, id).subscribe({
            next: (d) => {
                if (this.expanded.has(id)) {
                    this.expanded.set(id, d.calls || []);
                    this.cdr.markForCheck();
                }
            },
            error: () => {
                this.expanded.set(id, []);
                this.cdr.markForCheck();
            },
        });
    }

    timeline(id: number): IncidentGroupCall[] | null {
        return this.expanded.get(id) ?? null;
    }

    openDetail(id: number, quiet = false): void {
        if (!quiet) {
            this.detailLoading = true;
            this.cdr.markForCheck();
        }
        this.service.detail(this.pin, id).subscribe({
            next: (d) => {
                const sameIncident = this.detail?.incident.id === d.incident.id;
                if (!this.detail) {
                    this.feedScrollTop = this.scrollerEl?.nativeElement.scrollTop || 0;
                }
                this.detail = d;
                this.detailLoading = false;
                if (sameIncident) {
                    this.updateMarker();
                } else {
                    this.destroyMap();
                    setTimeout(() => this.scrollerEl?.nativeElement.scrollTo({ top: 0 }), 0);
                }
                this.cdr.markForCheck();
            },
            error: () => {
                this.detailLoading = false;
                this.snackBar.open('Could not open that incident.', '', { duration: 3000 });
                this.cdr.markForCheck();
            },
        });
    }

    backToFeed(): void {
        this.detail = null;
        this.destroyMap();
        this.cdr.markForCheck();
        setTimeout(() => this.scrollerEl?.nativeElement.scrollTo({ top: this.feedScrollTop }), 0);
    }

    play(callId: number, event?: Event): void {
        event?.stopPropagation();
        if (callId) {
            this.rdioScannerService.loadAndPlay(callId);
        }
    }

    /** Admins and social.post roles can post incidents to connected pages. */
    get canPostSocial(): boolean {
        return !!this.rdioScannerService.getConfig()?.options?.socialPosting;
    }

    postSocial(inc: RdioScannerIncidentGroup, event?: Event): void {
        event?.stopPropagation();
        const pin = this.pin;
        const data: SocialPostDialogData = {
            incidentId: inc.id,
            title: inc.address ? `${inc.title} · ${inc.address}` : inc.title,
            headers: pin ? new HttpHeaders().set('Authorization', `Bearer ${pin}`) : new HttpHeaders(),
        };
        this.matDialog.open(SocialPostDialogComponent, {
            data, width: '640px', maxWidth: '96vw', panelClass: 'social-post-panel', autoFocus: false,
        });
    }

    async share(inc: RdioScannerIncidentGroup, event?: Event): Promise<void> {
        event?.stopPropagation();
        const where = inc.address ? ` at ${inc.address}` : '';
        const units = inc.units.length ? ` — ${inc.units.join(', ')}` : '';
        const text = `${inc.title}${where} (${inc.systemLabel}, ${this.clock(inc.startedAt)}) #${inc.number}${units}`;
        const ok = await copyText(text);
        this.snackBar.open(ok ? 'Incident copied to clipboard' : 'Could not copy', '', { duration: 2500 });
    }

    // ── Display helpers ─────────────────────────────────────────────────────

    isActive(inc: RdioScannerIncidentGroup): boolean {
        return this.now < inc.activeUntil;
    }

    kind(inc: RdioScannerIncidentGroup): KindInfo {
        return KINDS[inc.kind] || KINDS['police'];
    }

    pinQuality(inc: RdioScannerIncidentGroup): { label: string; hint: string } | null {
        return PIN_QUALITY[inc.pinQuality] || null;
    }

    clock(ms: number): string {
        const twelve = !!this.rdioScannerService.getConfig()?.time12hFormat;
        return new Date(ms).toLocaleTimeString([], { hour: 'numeric', minute: '2-digit', hour12: twelve });
    }

    clockSeconds(ms: number): string {
        const twelve = !!this.rdioScannerService.getConfig()?.time12hFormat;
        return new Date(ms).toLocaleTimeString([], { hour: 'numeric', minute: '2-digit', second: '2-digit', hour12: twelve });
    }

    dateTime(ms: number): string {
        const d = new Date(ms);
        return `${d.toLocaleDateString([], { month: 'short', day: 'numeric' })}, ${this.clock(ms)}`;
    }

    ago(ms: number): string {
        const diff = Math.max(0, this.now - ms);
        return diff < 60000 ? 'just now' : this.span(diff) + ' ago';
    }

    span(diffMs: number): string {
        const min = Math.round(diffMs / 60000);
        if (min < 1) {
            return '<1 min';
        }
        if (min < 60) {
            return `${min} min`;
        }
        const h = Math.floor(min / 60);
        if (h < 48) {
            const m = min % 60;
            return m ? `${h}h ${m}m` : `${h}h`;
        }
        return `${Math.floor(h / 24)}d`;
    }

    /** Incidents at this address before the one on the detail page. */
    get priorAtAddress(): number {
        const d = this.detail;
        return d ? (d.history || []).filter((h) => h.startedAt < d.incident.startedAt).length : 0;
    }

    /** Date for history rows: adds the year once it is not this year. */
    historyDate(ms: number): string {
        const d = new Date(ms);
        const sameYear = d.getFullYear() === new Date(this.now).getFullYear();
        const day = d.toLocaleDateString([], sameYear
            ? { month: 'short', day: 'numeric' }
            : { month: 'short', day: 'numeric', year: 'numeric' });
        return `${day}, ${this.clock(ms)}`;
    }

    callLabel(c: IncidentGroupCall): string {
        if (c.isDispatch) {
            return 'Dispatch';
        }
        switch (c.joinedBy) {
            case 'address':
                return 'Same address';
            case 'unit':
                return 'Unit update';
        }
        return 'Update';
    }

    trackIncident = (_: number, inc: RdioScannerIncidentGroup): number => inc.id;
    trackCall = (_: number, c: IncidentGroupCall): number => c.callId;

    // ── Detail map ──────────────────────────────────────────────────────────

    private buildMap(): void {
        const el = this.detailMapEl?.nativeElement;
        const inc = this.detail?.incident;
        if (!el || !inc) {
            return;
        }
        this.destroyMap();
        this.mapFor = inc.id;
        if (!inc.lat && !inc.lon) {
            return;
        }
        this.ngZone.runOutsideAngular(() => {
            this.map = L.map(el, { zoomControl: true, attributionControl: true }).setView([inc.lat, inc.lon], inc.pinQuality === 'exact' ? 16 : 14);
            L.tileLayer(basemapTileUrl(TILE_CACHE_BUST), {
                maxZoom: 19,
                maxNativeZoom: 19,
                attribution: BASEMAP_ATTRIBUTION,
                crossOrigin: true,
            }).addTo(this.map);
            this.updateMarker();
            setTimeout(() => this.map?.invalidateSize(), 150);
        });
    }

    private marker: L.CircleMarker | null = null;

    private updateMarker(): void {
        const inc = this.detail?.incident;
        if (!this.map || !inc || (!inc.lat && !inc.lon)) {
            return;
        }
        this.marker?.remove();
        this.marker = L.circleMarker([inc.lat, inc.lon], {
            radius: 11,
            color: '#ffffff',
            weight: 2,
            fillColor: inc.severity === 'high' ? '#e5243b' : inc.severity === 'moderate' ? '#f08c1a' : '#d98b4a',
            fillOpacity: 0.85,
        }).addTo(this.map);
    }

    private destroyMap(): void {
        this.marker = null;
        this.map?.remove();
        this.map = null;
        this.mapFor = 0;
    }
}
