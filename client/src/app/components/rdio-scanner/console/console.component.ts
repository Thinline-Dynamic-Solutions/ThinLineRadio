/*
 * *****************************************************************************
 * Copyright (C) 2025 Thinline Dynamic Solutions
 *
 * Licensed under the GNU GPL v3 (or later). See LICENSE.
 *
 * Console scanner view — hybrid Thinline skin layout with board tiles:
 * Incidents · Map · Alerts · Transcripts (+ archive search) · Stats. A tile opens
 * over the board and closes back to it. Settings opens from the top bar;
 * recent calls sit under the scanner face, SELECT TG opens a channel pop-over.
 *
 * Wires scanner business behaviour (auth, live feed, playback, board tiles).
 * ****************************************************************************
 */

import {
  afterNextRender,
  ChangeDetectorRef,
  Component,
  ElementRef,
  EventEmitter,
  HostListener,
  Injector,
  NgZone,
  Input,
  OnChanges,
  OnDestroy,
  OnInit,
  Output,
  SimpleChanges,
  ViewChild,
  ChangeDetectionStrategy
} from '@angular/core';
import { FormBuilder, FormGroup } from '@angular/forms';
import { MatInput } from '@angular/material/input';
import { MatMenuTrigger } from '@angular/material/menu';
import { MatDialog } from '@angular/material/dialog';
import { MatSnackBar } from '@angular/material/snack-bar';
import { Title } from '@angular/platform-browser';
import { Subscription, timer } from 'rxjs';
import { RdioScannerPublicApiDialogComponent } from './public-api-dialog.component';
import { RdioScannerDelayQueueDialogComponent } from './delay-queue-dialog.component';

import packageInfo from '../../../../../package.json';
import {
    RdioScannerAvoidOptions,
    RdioScannerBeepStyle,
    RdioScannerCall,
    RdioScannerConfig,
    RdioScannerEvent,
    RdioScannerLivefeedMap,
    RdioScannerLivefeedMode,
} from '../rdio-scanner';
import { RdioScannerService } from '../rdio-scanner.service';
import { IncidentMapBridgeService } from '../incident-map/incident-map-bridge.service';
import { IncidentsService } from '../incident-map/incidents.service';
import { RdioScannerSearchComponent } from '../search/search.component';
import { RdioScannerSupportComponent } from '../main/support/support.component';
import { SettingsService } from '../settings/settings.service';
import { TagColorService } from '../tag-color.service';
import { TranscriptAnnotation, renderAnnotatedTranscript } from '../transcript-utils';
import {
    addTile, BOARD_TILES, BoardTile, COLS, layoutRows, moveTile, parseLayout, PlacedTile, readingOrder,
    Rect, removeTile, resizeTile, resolveLayout, SavedLayout, stepTile, swapTiles,
} from './board-layout';
import { formatCallUnitDisplay, formatUnitDisplay, resolveUnitLabelForSrc as resolveUnitLabel } from '../unit-utils';

/** A tile as the template draws it; no area means it is open without being on the board. */
interface BoardSlot { id: BoardTile; area: string | null; order: number; }

/** This browser's copy of the layout: used until the account's arrives, and by listeners without one. */
const BOARD_LAYOUT_KEY = 'tlr-board-layout';
/** Gap between tiles in px, as in `.tiles__grid`. */
const TILE_GAP = 12;

/** Sub-view inside the Transcripts tile. */
type TranscriptsPanelMode = 'transcripts' | 'archive';

/** One enabled talkgroup in the scan sweep, matching the mobile channel readout. */
interface ScanChannelView {
    system: string;
    label: string;
    name: string;
    tgid: string;
    tag: string;
    color: string;
    position: number;
    systemTotal: number;
}

/** sessionStorage key for an incident opened from a shared link. */
const LINKED_INCIDENT_KEY = 'tlr-linked-incident';

@Component({
    selector: 'rdio-scanner-console',
    templateUrl: './console.component.html',
    styleUrls: ['./console.component.scss'],
    changeDetection: ChangeDetectionStrategy.Eager,
    standalone: false
})
export class RdioScannerConsoleComponent implements OnChanges, OnDestroy, OnInit {

    // ────────────────────────────────────────────────────────────────────────
    // OUTPUTS — bubbled to the parent rdio-scanner.component
    // ────────────────────────────────────────────────────────────────────────

    @Output() toggleFullscreen = new EventEmitter<void>();
    @Output() signOut = new EventEmitter<void>();
    @Output() requestSubscribe = new EventEmitter<void>();
    @Output() requestLogin = new EventEmitter<void>();

    /** Skips user-visible side effects when this view is not active. */
    @Input() viewActive = true;

    /** Fullscreen map overlay; destroys the inline Map-tile instance while open. */
    mapPopoutOpen = false;

    @ViewChild('password', { read: MatInput }) private authPassword: MatInput | undefined;
    @ViewChild('archiveSearch') archiveSearch: RdioScannerSearchComponent | undefined;
    @ViewChild('shortcutsTrigger') private shortcutsTrigger: MatMenuTrigger | undefined;

    // ────────────────────────────────────────────────────────────────────────
    // BRANDING / CHROME
    // ────────────────────────────────────────────────────────────────────────

    branding = '';
    toolbarLogoUrl = '';
    toolbarLogoError = false;
    version = packageInfo.version;
    email = '';

    // ────────────────────────────────────────────────────────────────────────
    // LIVE CALL STATE
    // ────────────────────────────────────────────────────────────────────────

    /** Currently playing call (live feed) — undefined between calls. */
    call: RdioScannerCall | undefined;
    /** Last call that just finished — used briefly during transitions. */
    callPrevious: RdioScannerCall | undefined;
    /** Finished calls newest-first (pruned at ~2h). */
    callHistoryStore: RdioScannerCall[] = [];
    /** Pre-filtered slice of `callHistoryStore` for the "last hour" table. */
    callsLastHour: RdioScannerCall[] = [];
    /** Currently highlighted history row (for detail-pane). */
    selectedHistoryCall: RdioScannerCall | undefined;
    /** Source-unit label captured during audio playback (used by Now Playing). */
    callUnit = '';

    // ────────────────────────────────────────────────────────────────────────
    // LIVEFEED / TRANSPORT
    // ────────────────────────────────────────────────────────────────────────

    livefeedOffline = true;
    livefeedOnline = false;
    livefeedPaused = false;
    playbackMode = false;

    linked = false;
    listeners = 0;
    callQueue = 0;

    holdSys = false;
    holdTg = false;
    isFavorite = false;
    avoided = false;
    delayed = false;
    patched = false;

    volume = 100;
    /** Level to restore when unmuting. */
    private volumeBeforeMute = 100;
    clock = new Date();
    timeFormat: 'HH:mm' | 'h:mm a' = 'HH:mm';

    // ────────────────────────────────────────────────────────────────────────
    // AUTH (legacy unlock-code path — only active when user-registration is OFF)
    // ────────────────────────────────────────────────────────────────────────

    auth = false;
    authForm: FormGroup;
    userRegistrationEnabled = false;

    // ────────────────────────────────────────────────────────────────────────
    // SUBSCRIPTION / CHECKOUT
    // ────────────────────────────────────────────────────────────────────────

    showCheckout = false;
    subscriptionActive = false;
    subscriptionChecked = false;
    userEmail = '';
    isGroupAdminManaged = false;
    transferring = false;
    /** Free sign-up plan an expired user can switch to, if the server has one. */
    freePlanName = '';
    canChoosePaidPlan = false;
    /** The paid plan is past due or unpaid: a new card can still save it. */
    paymentProblem = false;
    /** Set when the server asks to confirm canceling a paid plan for the free one. */
    freeConfirmMessage = '';
    /** Public unpaid + available tiers for the subscribe modal picker. */
    checkoutTiers: {
        groupId: number;
        name: string;
        description?: string;
        pricingOptions: Array<{ priceId: string; label: string; amount: string; trialDays?: number }>;
        required?: boolean;
        included?: boolean;
    }[] | null = null;
    private subscriptionCheckInProgress = false;

    // ────────────────────────────────────────────────────────────────────────
    // TILES / CONFIG
    // ────────────────────────────────────────────────────────────────────────

    readonly tileInfo: Record<BoardTile, { label: string; icon: string }> = {
        incidents: { label: 'Incidents', icon: 'local_fire_department' },
        map: { label: 'Map', icon: 'map' },
        alerts: { label: 'Alerts', icon: 'notifications_none' },
        transcripts: { label: 'Transcripts', icon: 'subject' },
        archive: { label: 'Archive', icon: 'search' },
        stats: { label: 'Stats', icon: 'insights' },
    };

    /** The tile the listener opened; read `expandedTile`, which drops one the config now hides. */
    private selectedTile: BoardTile | null = null;
    /** The layout this user saved; undefined uses the standard one. */
    private savedLayout: SavedLayout | undefined;
    private savingLayout = false;
    private boardCache: { saved: SavedLayout | undefined; available: string; tiles: PlacedTile[] } | undefined;
    /** Layout being arranged; undefined outside edit mode. */
    private boardDraft: PlacedTile[] | undefined;
    /** Reset was the last thing done, so Done goes back to following the standard layout. */
    private draftIsDefault = false;
    /** The tile being dragged, where it started. It stays in that cell and follows the pointer. */
    dragFrom: PlacedTile | undefined;
    private cancelDrag: (() => void) | undefined;
    private settingsSub: Subscription | undefined;
    readonly resizeDirs = ['n', 'e', 's', 'w', 'ne', 'nw', 'se', 'sw'];
    /** Transcripts vs archive search within the open Transcripts tile. */
    transcriptsPanelMode: TranscriptsPanelMode = 'transcripts';
    /** Settings pop-over, opened from the top bar. */
    settingsOpen = false;
    /** SELECT TG pop-over. */
    channelPickerOpen = false;
    private openIncidentSub: Subscription | undefined;
    /** ?incident=ID from a shared link, opened once the Incidents tile exists. */
    private linkedIncidentId = 0;
    config: RdioScannerConfig | undefined;
    map: RdioScannerLivefeedMap = {};

    /** Cycles through `getEnabledSystems()` while scanning banner is shown. */
    currentScanningSystemIndex = 0;

    /** Enabled talkgroups walked while the live feed is searching. */
    scanChannels: ScanChannelView[] = [];
    scanChannelIndex = 0;
    /** 28-segment sweep, same count as the mobile scan bar. */
    readonly scanBarSegments = Array.from({ length: 28 }, (_, i) => i);
    private scanChannelsKey = '';

    // ────────────────────────────────────────────────────────────────────────
    // SUBSCRIPTIONS / STORED AUTH STATE
    // ────────────────────────────────────────────────────────────────────────

    private clockTimer: Subscription | undefined;
    private scanningSystemTimer: Subscription | undefined;
    private eventSubscription: Subscription;
    private storedPinAttempts = 0;
    private lastStoredPin: string | null = null;

    // ────────────────────────────────────────────────────────────────────────
    // CTOR / LIFECYCLE
    // ────────────────────────────────────────────────────────────────────────

    constructor(
        private rdioScannerService: RdioScannerService,
        private matSnackBar: MatSnackBar,
        private matDialog: MatDialog,
        private cdr: ChangeDetectorRef,
        private fb: FormBuilder,
        private tagColorService: TagColorService,
        private settingsService: SettingsService,
        private titleService: Title,
        private incidentMapBridge: IncidentMapBridgeService,
        private incidentsService: IncidentsService,
        private host: ElementRef<HTMLElement>,
        private injector: Injector,
        private zone: NgZone,
    ) {
        this.authForm = this.fb.group<{ password: string | null }>({ password: null });

        this.eventSubscription = this.rdioScannerService.event.subscribe(
            (event: RdioScannerEvent) => this.eventHandler(event),
        );

        if (typeof this.rdioScannerService.isLinked === 'function') {
            this.linked = this.rdioScannerService.isLinked();
        }

        const savedVolume = window?.localStorage?.getItem('rdio-scanner-volume');
        if (savedVolume) {
            const v = parseInt(savedVolume, 10);
            this.volume = (isNaN(v) || v < 0 || v > 100) ? 100 : v;
        }
        this.rdioScannerService.setVolume(this.volume / 100);
    }

    /**
     * A post links to /?incident=ID. Keep the id and drop it from the address
     * bar, so a reload or a later share doesn't reopen it.
     */
    private takeIncidentLink(): void {
        try {
            const url = new URL(window.location.href);
            const id = Number(url.searchParams.get('incident'));
            if (Number.isInteger(id) && id > 0) {
                // Survives a sign-in that reloads the page.
                sessionStorage.setItem(LINKED_INCIDENT_KEY, String(id));
                url.searchParams.delete('incident');
                window.history.replaceState(window.history.state, '', url.pathname + url.search + url.hash);
            }
            const kept = Number(sessionStorage.getItem(LINKED_INCIDENT_KEY));
            if (Number.isInteger(kept) && kept > 0) this.linkedIncidentId = kept;
        } catch {
            return;
        }
        this.openLinkedIncident();
    }

    /** Open the linked incident as soon as the Incidents tile is available. */
    private openLinkedIncident(): void {
        if (!this.linkedIncidentId || !this.showIncidentsTab) return;
        const id = this.linkedIncidentId;
        this.linkedIncidentId = 0;
        try { sessionStorage.removeItem(LINKED_INCIDENT_KEY); } catch { /* ignore */ }
        this.incidentMapBridge.requestOpenIncident({ incidentGroupId: id });
    }

    ngOnInit(): void {
        // A map pin opens its incident in the Incidents tile.
        this.openIncidentSub = this.incidentMapBridge.openIncident$.subscribe(() => {
            if (!this.showIncidentsTab) return;
            if (this.mapPopoutOpen) this.closeMapPopout();
            this.channelPickerOpen = false;
            this.settingsOpen = false;
            this.openTile('incidents');
            this.cdr.markForCheck();
        });
        this.loadBoardLayout();
        this.takeIncidentLink();
        this.syncClock();

        if (!this.toolbarLogoUrl) {
            this.toolbarLogoUrl = `${window.location.origin}/email-logo?t=${Date.now()}`;
        }

        const currentConfig = this.rdioScannerService.getConfig();
        if (currentConfig) {
            this.config = currentConfig;
            if (this.showIncidentMapTab) {
                this.incidentsService.prefetchDefault24h(this.rdioScannerService.readPin() || undefined);
            }
        }

        this.syncPageScrollMode();

        this.checkAutoStartLivefeed();
    }

    ngOnChanges(changes: SimpleChanges): void {
        if ('viewActive' in changes) {
            this.syncPageScrollMode();
        }
    }

    ngOnDestroy(): void {
        this.clockTimer?.unsubscribe();
        this.stopScanningAnimation();
        this.eventSubscription.unsubscribe();
        this.openIncidentSub?.unsubscribe();
        this.settingsSub?.unsubscribe();
        this.cancelDrag?.();
        // Strip document-scroll overrides when the view is destroyed so body
        // classes don't linger and relax the viewport-locked layout.
        try {
            document.body.classList.remove('tlr-page-scroll');
            document.body.classList.remove('tlr-channels-scroll');
            // Legacy class kept around briefly during refactor — strip it too
            // so older bundles never leave it dangling on the body.
            document.body.classList.remove('tlr-archive-scroll');
        } catch { /* SSR / detached DOM */ }
    }

    // ────────────────────────────────────────────────────────────────────────
    // DERIVED STATE
    // ────────────────────────────────────────────────────────────────────────

    get showListenersCount(): boolean {
        return this.config?.showListenersCount || false;
    }

    get isTranscriptionEnabled(): boolean {
        return this.config?.options?.transcriptionEnabled || false;
    }

    get isIncidentMappingEnabled(): boolean {
        return !!this.config?.options?.incidentMappingEnabled;
    }

    /** Missing flags mean the feature is on (servers and groups from before feature gates). */
    private featureOn(name: keyof NonNullable<NonNullable<RdioScannerConfig['options']>['features']>): boolean {
        return this.config?.options?.features?.[name] !== false;
    }

    get freeListening(): boolean {
        return !!this.config?.options?.freeListening;
    }

    get upgradeAvailable(): boolean {
        return !!this.config?.options?.upgradeAvailable;
    }

    /** Map tab requires transcription UI plus the server-wide incident mapping switch. */
    get showIncidentMapTab(): boolean {
        return this.isTranscriptionEnabled && this.isIncidentMappingEnabled;
    }

    openMapPopout(): void {
        if (this.mapLocked || !this.showIncidentMapTab) {
            return;
        }
        this.mapPopoutOpen = true;
        this.cdr.markForCheck();
        setTimeout(() => this.incidentMapBridge.getMap()?.invalidateMapSize(), 120);
        setTimeout(() => this.incidentMapBridge.getMap()?.invalidateMapSize(), 400);
    }

    closeMapPopout(): void {
        this.mapPopoutOpen = false;
        this.cdr.markForCheck();
        // Inline map remounts; resize after view init.
        setTimeout(() => this.incidentMapBridge.getMap()?.invalidateMapSize(), 120);
        setTimeout(() => this.incidentMapBridge.getMap()?.invalidateMapSize(), 400);
    }

    // Locked features keep their tab so tab positions stay fixed; the panel
    // shows an "Upgrade to view" card instead of the content.
    get replayLocked(): boolean { return !this.featureOn('replay'); }
    get channelsLocked(): boolean { return !this.featureOn('channels'); }
    get alertsLocked(): boolean { return !this.featureOn('alerts'); }
    get transcriptsLocked(): boolean { return !this.featureOn('transcripts'); }
    get statsLocked(): boolean { return !this.featureOn('stats'); }
    get mapLocked(): boolean { return !this.featureOn('map'); }
    get settingsLocked(): boolean { return !this.featureOn('settings'); }
    get alertsSideRailEnabled(): boolean { return this.featureOn('alertsSideRail'); }

    readonly lockedPreviewRows = [92, 74, 86, 60, 80, 68, 90, 55];

    /** Free listeners sign up; signed-in users manage their plan in Settings. */
    get canUpgradeFromLock(): boolean {
        return this.freeListening || !this.settingsLocked;
    }

    get upgradeLockLabel(): string {
        return this.freeListening ? 'Sign up to unlock' : 'See plans';
    }

    upgradeFromLock(): void {
        if (this.freeListening) {
            this.requestSubscribe.emit();
        } else if (!this.settingsLocked) {
            this.channelPickerOpen = false;
            this.settingsOpen = true;
        }
    }

    get isUserAuthenticated(): boolean {
        return !!this.rdioScannerService.readPin();
    }

    get isSystemAdmin(): boolean {
        return this.rdioScannerService.isSystemAdmin();
    }

    get hasAdminAccess(): boolean {
        return this.rdioScannerService.hasAdminAccess();
    }

    get publicApiEnabled(): boolean {
        return this.rdioScannerService.isPublicApiEnabled();
    }

    get delayModerator(): boolean {
        return this.config?.delayModerator === true;
    }

    /** Tiles this user can have, going by the server's switches. */
    private get availableTiles(): BoardTile[] {
        if (!this.config) return [];
        return BOARD_TILES.filter((tile) => {
            switch (tile) {
                case 'incidents': return this.showIncidentsTab;
                case 'map': return this.showIncidentMapTab;
                case 'archive': return !this.isTranscriptionEnabled;
                default: return this.isTranscriptionEnabled;
            }
        });
    }

    /** Tiles on the board and where they sit. */
    get boardTiles(): PlacedTile[] {
        const list = this.availableTiles;
        if (this.boardDraft) return this.boardDraft;
        const available = list.join();
        if (!this.boardCache || this.boardCache.saved !== this.savedLayout || this.boardCache.available !== available) {
            this.boardCache = { saved: this.savedLayout, available, tiles: resolveLayout(this.savedLayout, list) };
        }
        return this.boardCache.tiles;
    }

    get boardRows(): number {
        return layoutRows(this.boardTiles);
    }

    /**
     * Drawn in a fixed order and placed by CSS, so moving a tile never re-creates its panel.
     * A tile opened by a link or shortcut while off the board is drawn just for that.
     */
    get boardSlots(): BoardSlot[] {
        const tiles = this.boardTiles;
        const order = readingOrder(tiles).map((t) => t.id);
        return BOARD_TILES
            .filter((id) => order.includes(id) || id === this.expandedTile)
            .map((id) => {
                const at = this.dragFrom?.id === id ? this.dragFrom : tiles.find((t) => t.id === id);
                return { id, area: at ? this.gridArea(at) : null, order: order.indexOf(id) };
            });
    }

    get removedTiles(): BoardTile[] {
        return this.availableTiles.filter((id) => !this.boardTiles.some((t) => t.id === id));
    }

    get editingBoard(): boolean {
        return !!this.boardDraft;
    }

    /** Where the dragged tile will land. */
    get dragArea(): string | null {
        const to = this.dragFrom && this.boardTiles.find((t) => t.id === this.dragFrom?.id);
        return to ? this.gridArea(to) : null;
    }

    private gridArea(r: Rect): string {
        return `${r.y + 1} / ${r.x + 1} / span ${r.h} / span ${r.w}`;
    }

    /** The tile open over the board, or null while all of them show. */
    get expandedTile(): BoardTile | null {
        const tile = this.selectedTile;
        return tile && this.availableTiles.includes(tile) ? tile : null;
    }

    tileLocked(tile: BoardTile): boolean {
        switch (tile) {
            case 'incidents':
            case 'map': return this.mapLocked;
            case 'alerts': return this.alertsLocked;
            case 'transcripts': return this.transcriptsLocked;
            case 'archive': return this.replayLocked;
            case 'stats': return this.statsLocked;
        }
    }

    /** Grouped incident feed; needs the map plus the server's incident grouping switch. */
    get showIncidentsTab(): boolean {
        return this.showIncidentMapTab && !!this.config?.options?.incidentGroupingEnabled;
    }

    /** Archive search is open: the Archive tile, or Transcripts in archive mode. */
    get archiveViewActive(): boolean {
        const tile = this.expandedTile;
        return tile === 'archive' || (tile === 'transcripts' && this.transcriptsPanelMode === 'archive');
    }

    /** The rail stays mounted while hidden: it loads alerts and plays their sound for the page. */
    get alertsRailMounted(): boolean {
        return this.isTranscriptionEnabled && this.alertsSideRailEnabled;
    }

    /**
     * Recent-alerts rail rides along the open Incidents feed (or Transcripts without it).
     * The board has its own Alerts tile, and the other tiles use the width.
     */
    get alertsSidebarVisible(): boolean {
        if (!this.alertsRailMounted) return false;
        const tile = this.expandedTile;
        return tile === 'incidents' || (!this.showIncidentsTab && tile === 'transcripts');
    }

    get showScanningAnimation(): boolean {
        return this.livefeedOnline && !this.call && !this.livefeedPaused && this.callQueue === 0;
    }

    /** Talkgroup line on the side-rail LCD — stable label slot (scanning vs active vs idle). */
    get scannerTalkgroupLabel(): string {
        if (this.showScanningAnimation) {
            return '—';
        }
        if (this.call) {
            const tg = this.call.talkgroupData?.label || this.call.talkgroup;
            return tg != null && String(tg).trim() !== '' ? String(tg) : '—';
        }
        return '—';
    }

    /** Drives the header status pill colour and label. */
    get feedState(): 'live' | 'rx' | 'paused' | 'playback' | 'offline' {
        if (this.playbackMode) return 'playback';
        if (!this.livefeedOnline) return 'offline';
        if (this.livefeedPaused) return 'paused';
        return this.call ? 'rx' : 'live';
    }

    get feedStateLabel(): string {
        switch (this.feedState) {
            case 'rx': return 'Receiving';
            case 'live': return 'Live';
            case 'paused': return 'Paused';
            case 'playback': return 'Playback';
            default: return 'Feed off';
        }
    }

    get feedStateTooltip(): string {
        switch (this.feedState) {
            case 'rx':
            case 'live': return 'Live feed is on';
            case 'paused': return 'Live feed is paused (Space to resume)';
            case 'playback': return 'Playing a recorded call';
            default: return 'Live feed is off (L to start)';
        }
    }

    get volumeIcon(): string {
        if (this.volume === 0) return 'volume_off';
        return this.volume < 50 ? 'volume_down' : 'volume_up';
    }

    readonly shortcutList: ReadonlyArray<{ label: string; keys: string }> = [
        { label: 'Live feed on / off', keys: 'L' },
        { label: 'Pause / resume', keys: 'Space' },
        { label: 'Skip call', keys: 'S' },
        { label: 'Replay last call', keys: 'R' },
        { label: 'Avoid talkgroup', keys: 'A' },
        { label: 'Hold talkgroup', keys: 'H' },
        { label: 'Hold system', keys: 'Shift H' },
        { label: 'Mute / unmute', keys: 'M' },
        { label: 'Volume down / up', keys: '- +' },
        { label: 'Search archive', keys: '/' },
        { label: 'Back to tiles', keys: 'Esc' },
        { label: 'Show shortcuts', keys: '?' },
    ];

    /** Detail card source: live call wins; otherwise whichever history row is selected. */
    get detailCall(): RdioScannerCall | undefined {
        return this.call ?? this.selectedHistoryCall;
    }

    // ────────────────────────────────────────────────────────────────────────
    // TRANSPORT BUTTON ACTIONS
    // ────────────────────────────────────────────────────────────────────────

    /** Keypad order: Live Feed spans two columns of the 3-column grid. */
    readonly scannerKeyOrder = [
        'liveFeed', 'pause',
        'skipNext', 'replayLast', 'avoid',
        'holdSystem', 'holdTalkgroup', 'channelSelect',
    ] as const;

    executeButtonAction(key: string): void {
        switch (key) {
            case 'liveFeed':      this.livefeed(); break;
            case 'pause':         this.pause(); break;
            case 'replayLast':    this.replay(); break;
            case 'skipNext':      this.skip(); break;
            case 'avoid':         this.avoid(); break;
            case 'holdSystem':    this.holdSystem(); break;
            case 'holdTalkgroup': this.holdTalkgroup(); break;
            case 'channelSelect': this.showSelectPanel(); break;
        }
    }

    toolbarButtonLabel(key: string): string {
        const labels: Record<string, string> = {
            liveFeed: 'LIVE FEED',
            pause: this.livefeedPaused ? 'RESUME' : 'PAUSE',
            replayLast: 'REPLAY',
            skipNext: 'SKIP',
            avoid: 'AVOID TG',
            holdSystem: 'HOLD SYS',
            holdTalkgroup: 'HOLD TG',
            channelSelect: 'SELECT TG',
        };
        return labels[key] || key;
    }

    /** Material icon for the glass keypad, matching the mobile HUD keys. */
    scannerKeyIcon(key: string): string {
        switch (key) {
            case 'liveFeed': return 'settings_input_antenna';
            case 'pause': return this.livefeedPaused ? 'play_arrow' : 'pause';
            case 'replayLast': return 'restore';
            case 'skipNext': return 'skip_next';
            case 'avoid': return 'block';
            case 'holdSystem': return 'lock';
            case 'holdTalkgroup': return 'lock_outline';
            case 'channelSelect': return 'tune';
            default: return 'circle';
        }
    }

    scannerKeyState(key: string): {
        latched: boolean;
        showGreenLed: boolean;
        ledGreenLit: boolean;
        showRedLed: boolean;
        ledRedLit: boolean;
        pauseSquare: boolean;
    } {
        const off = {
            latched: false,
            showGreenLed: false,
            ledGreenLit: false,
            showRedLed: false,
            ledRedLit: false,
            pauseSquare: false,
        };
        switch (key) {
            case 'liveFeed':
                return {
                    ...off,
                    showGreenLed: true,
                    ledGreenLit: this.livefeedOnline,
                    latched: this.livefeedOnline,
                };
            case 'pause':
                return {
                    ...off,
                    latched: this.livefeedPaused,
                    pauseSquare: this.livefeedPaused,
                };
            case 'holdSystem':
                return {
                    ...off,
                    showRedLed: true,
                    ledRedLit: this.holdSys,
                    latched: this.holdSys,
                };
            case 'holdTalkgroup':
                return {
                    ...off,
                    showRedLed: true,
                    ledRedLit: this.holdTg,
                    latched: this.holdTg,
                };
            default:
                return off;
        }
    }

    toolbarTooltip(key: string): string {
        const paused = this.livefeedPaused ? 'Resume' : 'Pause';
        const tips: Record<string, string> = {
            liveFeed:      `${this.livefeedOnline ? 'Stop' : 'Start'} live feed (L)`,
            pause:         `${paused} (Space)`,
            replayLast:    'Replay last transmission (R)',
            skipNext:      'Skip current call (S)',
            avoid:         'Avoid talkgroup (A)',
            holdSystem:    'Hold current system (Shift+H)',
            holdTalkgroup: 'Hold current talkgroup (H)',
            channelSelect: 'Choose talkgroups',
        };
        return tips[key] || key;
    }

    // ────────────────────────────────────────────────────────────────────────
    // INDIVIDUAL TRANSPORT METHODS
    // ────────────────────────────────────────────────────────────────────────

    authenticate(password = this.authForm.get('password')?.value): void {
        if (password) {
            this.authForm.disable();
            this.rdioScannerService.authenticate(password);
        }
    }

    authFocus(): void {
        if (this.auth && this.authPassword instanceof MatInput) {
            this.authPassword.focus();
        }
    }

    livefeed(): void {
        if (this.auth) { this.authFocus(); return; }
        this.rdioScannerService.beep(
            this.livefeedOffline ? RdioScannerBeepStyle.Activate : RdioScannerBeepStyle.Deactivate,
        );
        this.rdioScannerService.livefeed();
    }

    pause(): void {
        if (this.auth) { this.authFocus(); return; }
        this.rdioScannerService.beep(
            this.livefeedPaused ? RdioScannerBeepStyle.Deactivate : RdioScannerBeepStyle.Activate,
        );
        this.rdioScannerService.pause();
    }

    skip(options?: { delay?: boolean }): void {
        if (this.auth) { this.authFocus(); return; }
        this.rdioScannerService.beep(RdioScannerBeepStyle.Activate);
        this.rdioScannerService.skip(options);
    }

    replay(): void {
        if (this.auth) { this.authFocus(); return; }
        if (!this.livefeedPaused && (this.call || this.callPrevious)) {
            this.rdioScannerService.beep(RdioScannerBeepStyle.Activate);
            this.rdioScannerService.replay();
        } else {
            this.rdioScannerService.beep(RdioScannerBeepStyle.Denied);
        }
    }

    avoid(options?: RdioScannerAvoidOptions): void {
        if (this.auth) { this.authFocus(); return; }
        const call = this.call || this.callPrevious;

        if (!options && !call) {
            this.rdioScannerService.beep(RdioScannerBeepStyle.Denied);
            return;
        }

        if (options) {
            this.rdioScannerService.avoid(options);
        } else if (call) {
            const isAvoided = this.rdioScannerService.isAvoided(call);
            const minutes = this.rdioScannerService.isAvoidedTimer(call);
            if (!isAvoided) {
                this.rdioScannerService.avoid({ status: false });
            } else if (!minutes) {
                this.rdioScannerService.avoid({ minutes: 30, status: false });
            } else if (minutes === 30) {
                this.rdioScannerService.avoid({ minutes: 60, status: false });
            } else if (minutes === 60) {
                this.rdioScannerService.avoid({ minutes: 120, status: false });
            } else {
                this.rdioScannerService.avoid({ status: true });
            }
        }

        if (call && this.rdioScannerService.isAvoided(call)) {
            this.rdioScannerService.beep(RdioScannerBeepStyle.Activate);
        } else {
            this.rdioScannerService.beep(RdioScannerBeepStyle.Deactivate);
        }
    }

    holdSystem(): void {
        if (this.auth) { this.authFocus(); return; }
        if (this.holdSys || this.call || this.callPrevious) {
            this.rdioScannerService.beep(
                this.holdSys ? RdioScannerBeepStyle.Deactivate : RdioScannerBeepStyle.Activate,
            );
            this.rdioScannerService.holdSystem();
        } else {
            this.rdioScannerService.beep(RdioScannerBeepStyle.Denied);
        }
    }

    holdTalkgroup(): void {
        if (this.auth) { this.authFocus(); return; }
        if (this.holdTg || this.call || this.callPrevious) {
            this.rdioScannerService.beep(
                this.holdTg ? RdioScannerBeepStyle.Deactivate : RdioScannerBeepStyle.Activate,
            );
            this.rdioScannerService.holdTalkgroup();
        } else {
            this.rdioScannerService.beep(RdioScannerBeepStyle.Denied);
        }
    }

    toggleFavorite(): void {
        if (this.auth) { this.authFocus(); return; }
        if (!this.call && !this.callPrevious) return;
        this.isFavorite = !this.isFavorite;
        this.rdioScannerService.beep();
    }

    stop(): void {
        this.rdioScannerService.stop();
    }

    onVolumeChange(newVolume: number): void {
        this.volume = newVolume;
        window?.localStorage?.setItem('rdio-scanner-volume', String(newVolume));
        this.rdioScannerService.setVolume(newVolume / 100);
    }

    toggleMute(): void {
        if (this.volume > 0) {
            this.volumeBeforeMute = this.volume;
            this.onVolumeChange(0);
        } else {
            this.onVolumeChange(this.volumeBeforeMute || 100);
        }
    }

    private nudgeVolume(delta: number): void {
        this.onVolumeChange(Math.max(0, Math.min(100, this.volume + delta)));
    }

    // ────────────────────────────────────────────────────────────────────────
    // KEYBOARD SHORTCUTS
    // ────────────────────────────────────────────────────────────────────────

    @HostListener('document:keydown', ['$event'])
    onKeydown(event: KeyboardEvent): void {
        if (!this.viewActive || this.auth || this.showCheckout) return;
        if (!this.subscriptionActive && this.subscriptionChecked) return;
        if (event.defaultPrevented || event.ctrlKey || event.metaKey || event.altKey || event.repeat) return;

        const target = event.target as HTMLElement | null;
        if (target?.closest('input, textarea, select, [contenteditable="true"], .mat-mdc-select, .cdk-overlay-pane')) return;

        // Space/Enter keep their native meaning on a focused control (except the scanner keys,
        // where Space should mean pause rather than re-clicking the last key pressed).
        const onControl = !!target?.closest('button, a, [role="button"], [role="tab"], [role="slider"], [role="switch"]');
        const onScannerKey = !!target?.closest('.scanner-key');
        if ((event.key === ' ' || event.key === 'Enter') && onControl && !onScannerKey) return;

        let handled = true;
        switch (event.key) {
            case ' ': this.pause(); break;
            case 'l': case 'L': this.livefeed(); break;
            case 's': case 'S': this.skip(); break;
            case 'r': case 'R': this.replay(); break;
            case 'a': case 'A': this.avoid(); break;
            case 'h': this.holdTalkgroup(); break;
            case 'H': this.holdSystem(); break;
            case 'm': case 'M': this.toggleMute(); break;
            case '-': case '_': this.nudgeVolume(-5); break;
            case '=': case '+': this.nudgeVolume(5); break;
            case '/': this.showSearchPanel(); break;
            case 'Escape':
                if (this.settingsOpen) this.closeSettings();
                else if (this.channelPickerOpen) this.closeChannelPicker();
                else if (this.mapPopoutOpen) this.closeMapPopout();
                else if (this.cancelDrag) this.cancelDrag();
                else if (this.editingBoard) this.finishBoardEdit();
                else if (this.expandedTile) this.closeTile();
                else handled = false;
                break;
            case '?': this.shortcutsTrigger?.toggleMenu(); break;
            default: handled = false;
        }
        if (handled) event.preventDefault();
    }

    // ────────────────────────────────────────────────────────────────────────
    // TILE NAVIGATION
    // ────────────────────────────────────────────────────────────────────────

    onTileClick(tile: BoardTile, event: MouseEvent): void {
        this.openTile(tile, true);
        // Opened from the keyboard (no click count): keep focus inside the tile. After a
        // mouse click it stays on the page, so Space still pauses the scanner.
        if (event.detail === 0) this.focusInTile(tile, '.tile__close');
    }

    closeTile(event?: MouseEvent): void {
        const tile = this.expandedTile;
        if (!tile) return;
        this.showTile(null, false);
        if (event?.detail === 0) this.focusInTile(tile, '.tile__open');
    }

    showSearchPanel(): void {
        if (this.isTranscriptionEnabled) {
            this.transcriptsPanelMode = 'archive';
            this.beepThenOpen('transcripts', true);
        } else {
            this.beepThenOpen('archive', true);
        }
    }

    /** SELECT TG opens the channel picker over the board. */
    showSelectPanel(): void {
        if (!this.config) return;
        if (this.auth) { this.authFocus(); return; }
        this.rdioScannerService.beep();
        this.channelPickerOpen = true;
        this.cdr.markForCheck();
    }

    closeChannelPicker(): void {
        this.channelPickerOpen = false;
        this.cdr.markForCheck();
    }

    showSettingsPanel(): void {
        if (!this.config) return;
        if (this.auth) { this.authFocus(); return; }
        this.rdioScannerService.beep();
        this.settingsOpen = true;
        this.cdr.markForCheck();
    }

    closeSettings(): void {
        this.settingsOpen = false;
        this.cdr.markForCheck();
    }

    /** Esc inside a pop-over closes only that pop-over, not the tile under it. */
    onOverlayEscape(event: Event): void {
        if (event.defaultPrevented) return;
        event.stopPropagation();
        if (this.settingsOpen) this.closeSettings();
        else this.closeChannelPicker();
    }

    showAlertsPanel(): void {
        if (!this.config || this.auth) {
            if (this.auth) this.authFocus();
            return;
        }
        if (!this.isTranscriptionEnabled) {
            this.matSnackBar.open('Alerts require transcription to be enabled on the server.', 'OK', { duration: 5000 });
            return;
        }
        this.rdioScannerService.beep();
        this.openTile('alerts');
    }

    openArchiveSearch(): void { this.showSearchPanel(); }

    setTranscriptsPanelMode(mode: TranscriptsPanelMode): void {
        if (this.transcriptsPanelMode === mode) {
            return;
        }
        if (mode === 'transcripts') {
            this.rdioScannerService.stopPlaybackMode();
        }
        this.transcriptsPanelMode = mode;
        if (mode === 'archive') {
            setTimeout(() => this.archiveSearch?.searchCalls(), 0);
        }
    }

    private beepThenOpen(tile: BoardTile, refreshArchiveSearch: boolean): void {
        if (!this.config) return;
        if (this.auth) { this.authFocus(); return; }
        this.rdioScannerService.beep();
        this.openTile(tile, refreshArchiveSearch);
    }

    // ────────────────────────────────────────────────────────────────────────
    // ARRANGING TILES
    // ────────────────────────────────────────────────────────────────────────

    private loadBoardLayout(): void {
        try {
            this.savedLayout = parseLayout(JSON.parse(localStorage.getItem(BOARD_LAYOUT_KEY) || 'null'));
        } catch { /* storage blocked or damaged: standard layout */ }
        // The account's settings are loaded at sign-in by several panels; take the layout from those.
        this.settingsSub = this.settingsService.watchSettings().subscribe((settings) => {
            if (this.savingLayout || !Object.keys(settings).length) return;
            const next = parseLayout(settings['boardLayout']);
            if (JSON.stringify(next) === JSON.stringify(this.savedLayout)) return;
            this.savedLayout = next;
            this.storeLayoutHere(next);
            this.refreshMapSize();
            this.cdr.markForCheck();
        });
    }

    private storeLayoutHere(layout: SavedLayout | undefined): void {
        try {
            if (layout) localStorage.setItem(BOARD_LAYOUT_KEY, JSON.stringify(layout));
            else localStorage.removeItem(BOARD_LAYOUT_KEY);
        } catch { /* storage blocked: the account still has it */ }
    }

    toggleBoardEdit(): void {
        if (this.editingBoard) {
            this.finishBoardEdit();
            return;
        }
        if (!this.config) return;
        if (this.auth) { this.authFocus(); return; }
        if (this.expandedTile) this.showTile(null, false);
        this.draftIsDefault = !this.savedLayout;
        this.boardDraft = this.boardTiles;
        this.refreshMapSize();
    }

    cancelBoardEdit(): void {
        this.cancelDrag?.();
        this.boardDraft = undefined;
        this.refreshMapSize();
    }

    finishBoardEdit(): void {
        this.cancelDrag?.();
        const tiles = this.boardDraft;
        if (!tiles) return;
        const available = this.availableTiles;
        const layout: SavedLayout | undefined = this.draftIsDefault ? undefined : {
            v: 1,
            tiles,
            // A tile the server has switched off for now stays removed if it was.
            hidden: BOARD_TILES.filter((id) => (available.includes(id)
                ? !tiles.some((t) => t.id === id)
                : !!this.savedLayout?.hidden.includes(id))),
        };
        this.boardDraft = undefined;
        this.refreshMapSize();
        if (JSON.stringify(layout) === JSON.stringify(this.savedLayout)) return;
        this.savedLayout = layout;
        this.storeLayoutHere(layout);
        if (this.isUserAuthenticated) this.saveLayoutToAccount(layout);
    }

    private saveLayoutToAccount(layout: SavedLayout | undefined): void {
        const failed = () => {
            this.savingLayout = false;
            this.matSnackBar.open('Your layout is saved in this browser only. The server could not be reached.', 'OK', { duration: 5000 });
        };
        this.savingLayout = true;
        // The settings are saved as one record, so start from the server's current copy.
        this.settingsService.getSettings().subscribe({
            next: (settings) => {
                this.settingsService.saveSettings({ ...settings, boardLayout: layout ?? null }).subscribe({
                    next: () => { this.savingLayout = false; },
                    error: failed,
                });
            },
            error: failed,
        });
    }

    resetBoard(): void {
        this.setDraft(resolveLayout(undefined, this.availableTiles));
        this.draftIsDefault = true;
        this.refreshMapSize();
    }

    addBoardTile(tile: BoardTile): void {
        this.setDraft(addTile(this.boardTiles, tile));
        this.refreshMapSize();
    }

    removeBoardTile(tile: BoardTile): void {
        this.setDraft(removeTile(this.boardTiles, tile));
        this.refreshMapSize();
    }

    /** Narrow screens list the tiles, so there a tile trades places with the one before or after it. */
    shiftTile(tile: BoardTile, by: number): void {
        const order = readingOrder(this.boardTiles).map((t) => t.id);
        const other = order[order.indexOf(tile) + by];
        if (!other) return;
        this.setDraft(swapTiles(this.boardTiles, tile, other));
        this.refreshMapSize();
    }

    onTileEditKey(tile: BoardTile, event: KeyboardEvent): void {
        const step = ({ ArrowLeft: [-1, 0], ArrowRight: [1, 0], ArrowUp: [0, -1], ArrowDown: [0, 1] } as Record<string, [number, number]>)[event.key];
        if (!step) return;
        event.preventDefault();
        const at = this.boardTiles.find((t) => t.id === tile);
        if (!at) return;
        // Resize from the right or bottom edge, or the opposite one where that is the board's own.
        const edge = step[0] ? (at.x + at.w === COLS ? 'w' : 'e') : (at.y + at.h === this.boardRows ? 'n' : 's');
        this.setDraft(event.shiftKey
            ? resizeTile(this.boardTiles, tile, edge, step[0], step[1])
            : stepTile(this.boardTiles, tile, step[0], step[1]));
        this.refreshMapSize();
    }

    /** Drag a tile (no `dir`) or one of its edges. */
    startTileDrag(tile: BoardTile, dir: string, event: PointerEvent): void {
        const handle = event.currentTarget as HTMLElement;
        const slot = handle.closest<HTMLElement>('.tile-slot');
        const grid = slot?.parentElement;
        const scroller = grid?.parentElement;
        const base = this.boardDraft;
        const from = base?.find((t) => t.id === tile);
        // On narrow screens the tiles are a list, not a grid.
        if (!slot || !grid || !scroller || !base || !from || this.cancelDrag || event.button !== 0 || getComputedStyle(grid).display !== 'grid') return;

        const box = grid.getBoundingClientRect();
        const colStep = (box.width + TILE_GAP) / COLS;
        const rowStep = (box.height + TILE_GAP) / layoutRows(base);
        const startScroll = scroller.scrollTop;
        const wasDefault = this.draftIsDefault;
        const listeners = new AbortController();
        let shown = JSON.stringify(base);

        const move = (e: PointerEvent) => {
            const view = scroller.getBoundingClientRect();
            if (e.clientY > view.bottom - 30) scroller.scrollTop += 12;
            else if (e.clientY < view.top + 30) scroller.scrollTop -= 12;

            const dx = e.clientX - event.clientX;
            const dy = e.clientY - event.clientY + scroller.scrollTop - startScroll;
            let next: PlacedTile[];
            if (dir) {
                next = resizeTile(base, tile, dir, Math.round(dx / colStep), Math.round(dy / rowStep));
            } else {
                slot.style.transform = `translate(${dx}px, ${dy}px)`;
                const col = (e.clientX - box.left) / colStep;
                const row = (e.clientY - box.top + scroller.scrollTop - startScroll) / rowStep;
                const over = base.find((t) => t.id !== tile && col >= t.x && col < t.x + t.w && row >= t.y && row < t.y + t.h);
                next = over
                    ? swapTiles(base, tile, over.id)
                    : moveTile(base, tile, from.x + Math.round(dx / colStep), from.y + Math.round(dy / rowStep));
            }
            const key = JSON.stringify(next);
            if (key === shown) return;
            shown = key;
            this.zone.run(() => this.setDraft(next));
        };
        const end = (keep: boolean) => {
            listeners.abort();
            this.cancelDrag = undefined;
            this.zone.run(() => {
                const before = this.slotRects();
                slot.style.transform = '';
                this.dragFrom = undefined;
                if (!keep) {
                    this.boardDraft = base;
                    this.draftIsDefault = wasDefault;
                }
                this.slideSlots(before);
                this.refreshMapSize();
                this.cdr.markForCheck();
            });
        };

        // Keeps the drag going outside the browser window; the listeners below work without it.
        try { handle.setPointerCapture(event.pointerId); } catch { /* pointer already gone */ }
        this.cancelDrag = () => end(false);
        if (!dir) this.dragFrom = from;
        // Outside Angular: the page only needs redrawing when a tile changes cells.
        this.zone.runOutsideAngular(() => {
            const on = (type: 'pointermove' | 'pointerup' | 'pointercancel', run: (e: PointerEvent) => void) =>
                window.addEventListener(type, (e) => { if (e.pointerId === event.pointerId) run(e); }, { signal: listeners.signal });
            on('pointermove', move);
            on('pointerup', () => end(true));
            on('pointercancel', () => end(false));
        });
    }

    private setDraft(next: PlacedTile[]): void {
        const before = this.slotRects();
        this.boardDraft = next;
        this.draftIsDefault = false;
        this.slideSlots(before);
        this.cdr.markForCheck();
    }

    private slotRects(): Map<string, DOMRect> {
        const slots = this.host.nativeElement.querySelectorAll<HTMLElement>('[data-slot]');
        return new Map(Array.from(slots, (el) => [el.dataset['slot'] as string, el.getBoundingClientRect()]));
    }

    /** Slide tiles from where they were to where they are now. */
    private slideSlots(before: Map<string, DOMRect>): void {
        if (window.matchMedia?.('(prefers-reduced-motion: reduce)').matches) return;
        afterNextRender(() => {
            this.host.nativeElement.querySelectorAll<HTMLElement>('[data-slot]').forEach((el) => {
                const from = before.get(el.dataset['slot'] as string);
                if (!from || el.dataset['slot'] === this.dragFrom?.id) return;
                const to = el.getBoundingClientRect();
                const dx = from.left - to.left;
                const dy = from.top - to.top;
                if (Math.abs(dx) < 1 && Math.abs(dy) < 1) return;
                el.animate([{ transform: `translate(${dx}px, ${dy}px)` }, { transform: 'none' }],
                    { duration: 180, easing: 'cubic-bezier(0.22, 1, 0.36, 1)' });
            });
        }, { injector: this.injector });
    }

    /** Leaflet has to be told when its tile changes size. */
    private refreshMapSize(): void {
        if (!this.showIncidentMapTab) return;
        setTimeout(() => this.incidentMapBridge.getMap()?.invalidateMapSize(), 80);
        setTimeout(() => this.incidentMapBridge.getMap()?.invalidateMapSize(), 280);
    }

    private openTile(tile: BoardTile, refreshArchiveSearch = false): void {
        if (this.editingBoard) this.finishBoardEdit();
        this.showTile(tile, refreshArchiveSearch);
    }

    /** Open a tile over the board, or go back to all of them with null. */
    private showTile(tile: BoardTile | null, refreshArchiveSearch: boolean): void {
        const previous = this.expandedTile;
        const wasArchive = this.archiveViewActive;
        const from = tile && tile !== previous ? this.tileElement(tile)?.getBoundingClientRect() : undefined;

        this.selectedTile = tile;
        // The tile previews transcripts, so it opens on them next time too.
        if (tile !== 'transcripts') this.transcriptsPanelMode = 'transcripts';

        if (wasArchive && !this.archiveViewActive) {
            this.rdioScannerService.stopPlaybackMode();
        }
        if (refreshArchiveSearch && this.archiveViewActive) {
            setTimeout(() => this.archiveSearch?.searchCalls(), 0);
        }
        // The map's own tile or the alerts rail beside it changed size.
        if (tile !== previous) this.refreshMapSize();
        this.syncPageScrollMode();
        this.cdr.markForCheck();
        if (tile && from) this.growTile(tile, from);
    }

    private tileElement(tile: BoardTile): HTMLElement | null {
        return this.host.nativeElement.querySelector<HTMLElement>(`[data-tile="${tile}"]`);
    }

    private focusInTile(tile: BoardTile, selector: string): void {
        afterNextRender(() => this.tileElement(tile)?.querySelector<HTMLElement>(selector)?.focus(), { injector: this.injector });
    }

    /** Uncover the opened tile outward from where it sat on the board. */
    private growTile(tile: BoardTile, from: DOMRect): void {
        if (window.matchMedia?.('(prefers-reduced-motion: reduce)').matches) return;
        afterNextRender(() => {
            const el = this.tileElement(tile);
            if (!el?.animate) return;
            const to = el.getBoundingClientRect();
            const edge = (px: number) => `${Math.max(0, Math.round(px))}px`;
            const start = [from.top - to.top, to.right - from.right, to.bottom - from.bottom, from.left - to.left].map(edge).join(' ');
            el.animate(
                [{ clipPath: `inset(${start} round 16px)` }, { clipPath: 'inset(0px 0px 0px 0px round 16px)' }],
                { duration: 220, easing: 'cubic-bezier(0.22, 1, 0.36, 1)' },
            );
        }, { injector: this.injector });
    }

    /**
     * The board fits the viewport and panels scroll inside their tile
     * (see `.tile__body` in console.component.scss), so the page never scrolls.
     */
    private syncPageScrollMode(): void {
        if (typeof document === 'undefined') return;
        document.body.classList.remove('tlr-page-scroll');
        document.body.classList.remove('tlr-channels-scroll');
    }

    // ────────────────────────────────────────────────────────────────────────
    // HEADER ACTIONS
    // ────────────────────────────────────────────────────────────────────────

    openDelayQueueDialog(): void {
        this.matDialog.open(RdioScannerDelayQueueDialogComponent, {
            width: '560px',
            maxWidth: '95vw',
            autoFocus: false,
        });
    }

    openPublicApiDialog(): void {
        this.matDialog.open(RdioScannerPublicApiDialogComponent, {
            width: '640px',
            maxWidth: '95vw',
            autoFocus: false,
            panelClass: 'tlr-lcd-dialog',
            backdropClass: 'tlr-lcd-dialog-backdrop',
        });
    }

    openAdminPanel(): void {
        const pin = this.rdioScannerService.readPin();
        if (!pin) return;

        fetch('/api/admin/sso', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ pin }),
        })
            .then(r => r.ok ? r.json() : Promise.reject(r.status))
            .then((data: any) => {
                if (data?.token) {
                    window.open(`/admin?sso_token=${encodeURIComponent(data.token)}`, '_blank');
                }
            })
            .catch(() => window.open('/admin', '_blank'));
    }

    onSignOut(): void {
        this.rdioScannerService.disconnect();
        this.subscriptionActive = false;
        this.subscriptionChecked = false;
        this.showCheckout = false;
        this.isGroupAdminManaged = false;
        this.signOut.emit();
    }

    onUpgradeSubscribe(): void {
        this.requestSubscribe.emit();
    }

    onLogIn(): void {
        this.requestLogin.emit();
    }

    showHelp(): void {
        this.matSnackBar.openFromComponent(RdioScannerSupportComponent, { data: { email: this.email } });
    }

    // ────────────────────────────────────────────────────────────────────────
    // BRANDING / LOGO
    // ────────────────────────────────────────────────────────────────────────

    getToolbarLogoBorderRadius(): string {
        const borderRadius = this.config?.options?.emailLogoBorderRadius;
        return borderRadius && borderRadius.trim() !== '' ? borderRadius : '8px';
    }

    onToolbarLogoError(event: Event): void {
        this.toolbarLogoError = true;
        const img = event.target as HTMLImageElement;
        if (img) img.style.display = 'none';
    }

    // ────────────────────────────────────────────────────────────────────────
    // CALL DETAIL HELPERS
    // ────────────────────────────────────────────────────────────────────────

    renderTranscript(transcript: string, annotations?: TranscriptAnnotation[]): string {
        return renderAnnotatedTranscript(transcript, annotations);
    }

    displayTgidForCall(call: RdioScannerCall | undefined): string {
        if (!call) return '—';
        if (this.isAfsSystem(call)) return this.formatAfs(call.talkgroup);
        return String(call.talkgroup ?? '0');
    }

    displayUnitForCall(call: RdioScannerCall | undefined): string {
        return formatCallUnitDisplay(call);
    }

    /** Compact length for Recent rows (e.g. 11s); blank when unknown. */
    formatRecentDuration(seconds?: number | null): string {
        if (seconds == null || !Number.isFinite(seconds) || seconds <= 0) {
            return '';
        }
        return `${Math.round(seconds)}s`;
    }

    /** Control site label when upload included site / siteRef (#368). */
    callSiteLabel(call: RdioScannerCall | undefined): string {
        if (!call) return '';
        const label = call.siteData?.label?.trim();
        if (label) return label;
        const ref = call.siteData?.siteRef ?? call.site;
        if (ref == null || ref === 0) return '';
        return `Site ${ref}`;
    }

    /** Now-playing row prefers the live `callUnit` if it matches; otherwise falls back to the static unit. */
    displaySourceForNowPlaying(call: RdioScannerCall): string {
        if (this.call?.id != null && call.id === this.call.id) {
            const u = this.callUnit?.trim() ?? '';
            if (u !== '' && u !== '0' && this.displayStringBelongsToCall(call, u)) return u;
        }
        return this.displayUnitForCall(call);
    }

    formatFrequencyMHz(frequency: number | undefined): string {
        if (typeof frequency !== 'number' || frequency === 0) return '';
        const mhz = frequency / 1000000;
        const [integer, decimals] = mhz.toFixed(7).split('.');
        return `${integer.padStart(3, '0')}.${decimals} MHz`;
    }

    getTransmissionHistoryTagColor(call: RdioScannerCall | undefined): string {
        if (!call) return 'transparent';
        if (call.tagData?.led) return this.tagColorService.getTagColor(call.tagData.led);
        if (call.talkgroupData?.tag) return this.tagColorService.getTagColor(call.talkgroupData.tag);
        return 'transparent';
    }

    /** Tag label for the mobile-style now-playing grid. */
    nowPlayingTagLabel(call: RdioScannerCall | undefined): string {
        if (!call) return '—';
        const raw = call.talkgroupData?.tag || call.tagData?.label || call.tagData?.led;
        if (raw == null || String(raw).trim() === '') return '—';
        return this.tagColorService.resolveTagLabel(raw);
    }

    /** CSS color for talkgroup card border/glow; falls back to primary neon. */
    nowPlayingTagColor(call: RdioScannerCall | undefined): string {
        const col = this.getTransmissionHistoryTagColor(call);
        if (!col || col === 'transparent') return 'var(--tlr-primary, #39ff14)';
        return col;
    }

    getTransmissionHistoryBackgroundColor(call: RdioScannerCall | undefined): string {
        const color = this.getTransmissionHistoryTagColor(call);
        if (color === 'transparent') return 'transparent';
        const r = parseInt(color.slice(1, 3), 16);
        const g = parseInt(color.slice(3, 5), 16);
        const b = parseInt(color.slice(5, 7), 16);
        return `rgba(${r}, ${g}, ${b}, 0.07)`;
    }

    /** Tag colour for the row's leading bar; neutral line colour when the call has no tag. */
    rowTagColor(call: RdioScannerCall | undefined): string {
        const color = this.getTransmissionHistoryTagColor(call);
        return color === 'transparent' ? 'rgba(255, 255, 255, 0.14)' : color;
    }

    nowPlayingRowAccent(call: RdioScannerCall): string {
        const col = this.getTransmissionHistoryTagColor(call);
        if (!col || col === 'transparent') return 'inset 3px 0 0 var(--tlr-primary, #39ff14)';
        return `inset 3px 0 0 ${col}`;
    }

    isRowPlaying(c: RdioScannerCall): boolean {
        return !!this.call?.id && !!c?.id && this.call!.id === c.id;
    }

    /** Suppress the duplicate detail-grid when the selected row IS the live now-playing line. */
    showDetailFieldGrid(dc: RdioScannerCall): boolean {
        if (!this.call || dc.id == null || this.call.id == null) return true;
        return dc.id !== this.call.id;
    }

    onHistoryRowClick(c: RdioScannerCall): void {
        if (!c || this.auth) {
            if (this.auth) this.authFocus();
            return;
        }
        this.selectedHistoryCall = c;
        this.rdioScannerService.beep();
        this.playCallFromHistoryEntry(c, {
            preserveQueue: this.livefeedOnline && !this.playbackMode,
        });
    }

    getDelayedText(): string {
        if (this.playbackMode) return 'PLAYBACK';
        if (this.delayed) return 'DELAYED';
        return 'LIVE';
    }

    getDelayedTooltip(): string {
        if (this.playbackMode) return 'Playing from archive or search';
        if (this.delayed) return 'Feed delay reported for this call';
        return 'Live audio';
    }

    // ────────────────────────────────────────────────────────────────────────
    // SCANNING ANIMATION
    // ────────────────────────────────────────────────────────────────────────

    getEnabledSystems(): Array<{ id: number; label: string }> {
        if (!this.config?.systems || !this.map) return [];

        // Hold modes pin us to a single system.
        if ((this.holdSys || this.holdTg) && (this.call || this.callPrevious)) {
            const heldSystemId = (this.call || this.callPrevious)?.system;
            if (heldSystemId !== undefined) {
                const heldSystem = this.config.systems.find(s => s.id === heldSystemId);
                if (heldSystem) return [{ id: heldSystem.id, label: heldSystem.label }];
            }
        }

        const enabled: Array<{ id: number; label: string }> = [];
        for (const system of this.config.systems) {
            const sysMap = this.map[system.id];
            if (!sysMap) continue;
            const hasActive = Object.keys(sysMap).some(tgId => sysMap[+tgId]?.active === true);
            if (hasActive) enabled.push({ id: system.id, label: system.label });
        }
        return enabled;
    }

    getCurrentScanningSystem(): string {
        const enabled = this.getEnabledSystems();
        if (enabled.length === 0) return '';
        return enabled[this.currentScanningSystemIndex]?.label || enabled[0]?.label || '';
    }

    /** Channel under the scan head, or undefined when the feed is not searching. */
    get currentScanChannel(): ScanChannelView | undefined {
        if (!this.showScanningAnimation || this.scanChannels.length === 0) return undefined;
        return this.scanChannels[this.scanChannelIndex % this.scanChannels.length];
    }

    /** `CH 001/018` counter for the channel currently lit. */
    get scanChannelCounter(): string {
        const ch = this.currentScanChannel;
        if (!ch) return '';
        const width = Math.min(5, Math.max(3, String(ch.systemTotal).length));
        const pad = (n: number) => String(n).padStart(width, '0');
        return `CH ${pad(ch.position)}/${pad(ch.systemTotal)}`;
    }

    get lcdSystemLabel(): string {
        const ch = this.currentScanChannel;
        if (ch) return ch.system;
        if (!this.call) return '—';
        return String(this.call.systemData?.label || this.call.system || '—');
    }

    get lcdTagLabel(): string {
        const ch = this.currentScanChannel;
        if (ch) return ch.tag || '—';
        return this.nowPlayingTagLabel(this.call);
    }

    get lcdTgid(): string {
        const ch = this.currentScanChannel;
        if (ch) return ch.tgid;
        return this.call ? this.displayTgidForCall(this.call) : '—';
    }

    private updateScanningAnimation(): void {
        if (!this.showScanningAnimation) {
            this.stopScanningAnimation();
            return;
        }
        this.rebuildScanChannels();
        if (this.scanningSystemTimer) return;
        this.scanChannelIndex = 0;
        this.currentScanningSystemIndex = 0;
        // Same step as the mobile channel sweep. The segmented bar is CSS.
        this.scanningSystemTimer = timer(182, 182).subscribe(() => {
            const n = this.scanChannels.length;
            if (n > 1) this.scanChannelIndex = (this.scanChannelIndex + 1) % n;
            const systems = this.getEnabledSystems();
            if (systems.length > 1 && this.scanChannelIndex === 0) {
                this.currentScanningSystemIndex = (this.currentScanningSystemIndex + 1) % systems.length;
            }
        });
    }

    /** Enabled talkgroups in system order, narrowed to a hold when one is on. */
    private rebuildScanChannels(): void {
        const key = this.scanChannelsCacheKey();
        if (key === this.scanChannelsKey) return;
        this.scanChannelsKey = key;
        this.scanChannels = this.collectScanChannels();
        if (this.scanChannelIndex >= this.scanChannels.length) this.scanChannelIndex = 0;
    }

    private scanChannelsCacheKey(): string {
        const active: string[] = [];
        const map = this.map;
        if (map) {
            for (const sysId of Object.keys(map)) {
                const sys = map[+sysId];
                if (!sys) continue;
                for (const tgId of Object.keys(sys)) {
                    if (sys[+tgId]?.active) active.push(`${sysId}:${tgId}`);
                }
            }
        }
        const held = this.call || this.callPrevious;
        return [
            active.join(','),
            this.holdSys ? 1 : 0,
            this.holdTg ? 1 : 0,
            held?.system ?? '',
            held?.talkgroup ?? '',
        ].join('|');
    }

    private collectScanChannels(): ScanChannelView[] {
        const systems = this.config?.systems;
        if (!systems?.length || !this.map) return [];

        const held = (this.holdSys || this.holdTg) ? (this.call || this.callPrevious) : undefined;
        const raw: Array<Omit<ScanChannelView, 'position' | 'systemTotal'>> = [];

        for (const system of systems) {
            if (this.holdSys && held && system.id !== held.system) continue;
            const sysMap = this.map[system.id];
            if (!sysMap) continue;
            for (const tg of system.talkgroups || []) {
                if (!sysMap[tg.id]?.active) continue;
                if (this.holdTg && (!held || system.id !== held.system || tg.id !== held.talkgroup)) continue;
                const label = (tg.label || tg.name || String(tg.id)).trim();
                const nameRaw = (tg.name || '').trim();
                const tagRaw = (tg.tag || '').trim();
                raw.push({
                    system: system.label,
                    label,
                    name: nameRaw && nameRaw.toLowerCase() !== label.toLowerCase() ? nameRaw : '',
                    tgid: system.type === 'provoice' || tg.type === 'provoice'
                        ? this.formatAfs(tg.id)
                        : String(tg.id),
                    tag: tagRaw ? this.tagColorService.resolveTagLabel(tagRaw) : '',
                    color: tagRaw ? this.tagColorService.getTagColor(tagRaw) : 'transparent',
                });
            }
        }

        const totals = new Map<string, number>();
        for (const ch of raw) totals.set(ch.system, (totals.get(ch.system) ?? 0) + 1);

        const sequence: ScanChannelView[] = [];
        let current = '';
        let pos = 0;
        for (const ch of raw) {
            if (ch.system !== current) {
                current = ch.system;
                pos = 0;
            }
            pos++;
            sequence.push({ ...ch, position: pos, systemTotal: totals.get(ch.system) ?? pos });
        }
        return sequence;
    }

    private stopScanningAnimation(): void {
        this.scanningSystemTimer?.unsubscribe();
        this.scanningSystemTimer = undefined;
        this.currentScanningSystemIndex = 0;
        this.scanChannelIndex = 0;
        this.scanChannels = [];
        this.scanChannelsKey = '';
    }

    // ────────────────────────────────────────────────────────────────────────
    // SUBSCRIPTION / CHECKOUT
    // ────────────────────────────────────────────────────────────────────────

    checkSubscriptionStatus(): void {
        if (this.subscriptionCheckInProgress) return;
        if (this.subscriptionChecked && this.subscriptionActive) return;
        if (this.subscriptionChecked && !this.subscriptionActive) this.subscriptionChecked = false;

        this.subscriptionCheckInProgress = true;

        // No paywall configured ⇒ allow access immediately.
        if (!this.config?.options?.stripePaywallEnabled) {
            this.subscriptionActive = true;
            this.subscriptionChecked = true;
            this.showCheckout = false;
            this.subscriptionCheckInProgress = false;
            this.cdr.detectChanges();
            return;
        }

        this.checkUserSubscription();
    }

    /**
     * Build subscribe-modal tiers from /api/account:
     * unpaid memberships (required) + other public available tiers (optional, selected by default).
     */
    private buildCheckoutTiers(account: any): {
        groupId: number;
        name: string;
        description?: string;
        pricingOptions: Array<{ priceId: string; label: string; amount: string; trialDays?: number }>;
        required?: boolean;
        included?: boolean;
    }[] {
        const out: {
            groupId: number;
            name: string;
            description?: string;
            pricingOptions: Array<{ priceId: string; label: string; amount: string; trialDays?: number }>;
            required?: boolean;
            included?: boolean;
        }[] = [];
        const seen = new Set<number>();

        const pushTier = (src: any, required: boolean, included: boolean) => {
            const groupId = Number(src?.groupId);
            const opts = src?.pricingOptions;
            if (!groupId || seen.has(groupId) || !Array.isArray(opts) || !opts.length) {
                return;
            }
            if (src.billingEnabled === false) {
                return;
            }
            seen.add(groupId);
            out.push({
                groupId,
                name: src.name || `Tier ${groupId}`,
                description: src.description || '',
                pricingOptions: opts,
                required,
                included,
            });
        };

        const unpaid = Array.isArray(account?.unpaidCheckoutItems) ? account.unpaidCheckoutItems : [];
        for (const u of unpaid) {
            pushTier(u, true, true);
        }
        if (!unpaid.length && Array.isArray(account?.memberships)) {
            for (const m of account.memberships) {
                if (m?.billingEnabled && m?.selfBillable && !m?.paid && m?.pricingOptions?.length) {
                    pushTier(m, true, true);
                }
            }
        }
        for (const t of account?.availableTiers || []) {
            if (t?.billingEnabled && t?.pricingOptions?.length) {
                // Shown as alternate single-select options (one plan total).
                pushTier(t, false, false);
            }
        }
        return out;
    }

    private checkUserSubscription(): void {
        const pin = this.rdioScannerService.readPin();
        if (!pin) return;

        fetch(`/api/account?pin=${encodeURIComponent(pin)}`)
            .then(r => r.ok ? r.json() : Promise.reject(new Error('Failed to fetch account info')))
            .then(data => {
                if (data.email) this.userEmail = data.email;
                this.checkoutTiers = this.buildCheckoutTiers(data);

                const isAdminManagedNonAdmin =
                    data.subscriptionStatusDisplay === 'group_admin_managed'
                    || data.subscriptionStatus === 'group_admin_managed';
                const billingRequired = data.billingRequired === true;
                this.freePlanName = data.pinExpired ? (data.freePlanName || '') : '';
                this.paymentProblem = data.subscriptionStatus === 'past_due' || data.subscriptionStatus === 'unpaid';
                this.freeConfirmMessage = '';

                // Easiest case — no billing required & not in group_admin mode.
                if (!billingRequired && !isAdminManagedNonAdmin && !data.pinExpired) {
                    this.subscriptionActive = true;
                    this.subscriptionChecked = true;
                    this.showCheckout = false;
                    this.subscriptionCheckInProgress = false;
                    return;
                }

                const isSubActive = data.subscriptionStatus === 'active' || data.subscriptionStatus === 'trialing';
                const isPinValid = !data.pinExpired;
                const hasPricingOptions = !!(this.config?.options?.pricingOptions
                    && this.config.options.pricingOptions.length > 0);
                const hasCheckoutTiers = !!(this.checkoutTiers && this.checkoutTiers.length > 0);
                const canShowCheckout = hasCheckoutTiers || hasPricingOptions;
                const isAdminNeedsSubscription = billingRequired && data.isGroupAdmin && !isAdminManagedNonAdmin;

                if (isAdminNeedsSubscription) {
                    if (isSubActive && isPinValid) {
                        this.subscriptionActive = true;
                        this.subscriptionChecked = true;
                        this.showCheckout = false;
                        this.isGroupAdminManaged = false;
                    } else {
                        this.subscriptionActive = false;
                        this.subscriptionChecked = true;
                        this.isGroupAdminManaged = false;
                        this.showCheckout = canShowCheckout;
                        this.cdr.detectChanges();
                    }
                    this.subscriptionCheckInProgress = false;
                    return;
                }

                if (isAdminManagedNonAdmin) {
                    if (!isSubActive) {
                        this.subscriptionActive = false;
                        this.subscriptionChecked = true;
                        this.isGroupAdminManaged = true;
                        this.showCheckout = false;
                    } else if (isPinValid) {
                        this.subscriptionActive = true;
                        this.subscriptionChecked = true;
                        this.isGroupAdminManaged = false;
                        this.showCheckout = false;
                    } else {
                        this.subscriptionActive = false;
                        this.subscriptionChecked = true;
                        this.isGroupAdminManaged = true;
                        this.showCheckout = false;
                    }
                    this.subscriptionCheckInProgress = false;
                    this.cdr.detectChanges();
                    return;
                }

                // Standard user — PIN-based grace period covers brief billing dips.
                if (isPinValid) {
                    this.subscriptionActive = true;
                    this.subscriptionChecked = true;
                    this.showCheckout = false;
                    this.isGroupAdminManaged = false;
                } else {
                    this.subscriptionActive = false;
                    this.subscriptionChecked = true;
                    this.isGroupAdminManaged = false;
                    this.canChoosePaidPlan = canShowCheckout;
                    // With a free plan on offer, show both choices before the paid checkout.
                    this.showCheckout = canShowCheckout && !this.freePlanName;
                    this.cdr.detectChanges();
                }
                this.subscriptionCheckInProgress = false;
            })
            .catch(() => {
                // Don't lock people out on a transient fetch error.
                this.subscriptionActive = true;
                this.subscriptionChecked = true;
                this.showCheckout = false;
                this.subscriptionCheckInProgress = false;
                this.cdr.detectChanges();
            });
    }

    /**
     * Moves an expired listener to the free plan. Doing so cancels a paid plan
     * that still bills, so the server first answers 409 with an explanation;
     * the listener then confirms (or updates their card instead).
     */
    continueFree(confirmCancelPaidPlan = false): void {
        if (this.transferring) return;
        const pin = this.rdioScannerService.readPin();
        if (!pin) return;
        this.transferring = true;
        fetch('/api/user/continue-free', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ pin, confirmCancelPaidPlan }),
        })
            .then(async r => {
                if (r.ok) return r.json();
                const text = (await r.text()).trim();
                let body: any = null;
                try { body = JSON.parse(text); } catch { /* plain-text error */ }
                if (r.status === 409 && body?.code === 'paid_plan_still_billing') {
                    this.paymentProblem = body.paymentProblem === true;
                    this.freeConfirmMessage = body.error || 'Switching to the free plan cancels your paid plan right away.';
                    return null;
                }
                throw new Error(body?.error || text || 'Could not switch plans');
            })
            .then(result => {
                if (result === null) {
                    this.transferring = false;
                    this.cdr.detectChanges();
                    return;
                }
                window.location.reload();
            })
            .catch(err => {
                this.transferring = false;
                this.matSnackBar.open(err.message, 'Close', { duration: 8000 });
                this.cdr.detectChanges();
            });
    }

    keepPaidPlan(): void {
        this.freeConfirmMessage = '';
        this.cdr.detectChanges();
    }

    /** Opens the Stripe billing portal so a past-due listener can fix their card. */
    updatePaymentMethod(): void {
        if (this.transferring) return;
        const pin = this.rdioScannerService.readPin();
        if (!pin) return;
        this.transferring = true;
        fetch(`/api/billing/portal?pin=${encodeURIComponent(pin)}`, {
            method: 'POST',
            headers: { 'Content-Type': 'application/json', 'Authorization': `Bearer ${pin}` },
            body: JSON.stringify({ returnUrl: window.location.href }),
        })
            .then(async r => {
                const body = await r.json().catch(() => ({}));
                if (!r.ok || !body?.url) throw new Error(body?.error || 'Could not open the billing page');
                window.location.href = body.url;
            })
            .catch(err => {
                this.transferring = false;
                this.matSnackBar.open(err.message, 'Close', { duration: 8000 });
                this.cdr.detectChanges();
            });
    }

    transferToPersonalSubscription(): void {
        if (this.transferring) return;
        this.transferring = true;
        const pin = this.rdioScannerService.readPin();
        if (!pin) { this.transferring = false; return; }

        fetch('/api/user/transfer-to-public', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ pin }),
        })
            .then(r => {
                if (!r.ok) return r.json().then(err => { throw new Error(err.message || 'Transfer failed'); });
                return r.json();
            })
            .then(() => window.location.reload())
            .catch(err => {
                alert('Failed to transfer to personal subscription: ' + err.message);
                this.transferring = false;
            });
    }

    onCheckoutSuccess(_event: any): void {
        this.showCheckout = false;
        this.subscriptionActive = true;
        window.location.reload();
    }

    onCheckoutError(_event: any): void {
        // Keep checkout open on error — Stripe surface handles inline messaging.
    }

    onCheckoutCancel(): void {
        this.showCheckout = false;
        this.rdioScannerService.disconnect();
        this.subscriptionActive = false;
        this.subscriptionChecked = false;
        this.isGroupAdminManaged = false;
        this.signOut.emit();
    }

    // ────────────────────────────────────────────────────────────────────────
    // EVENT HANDLER (websocket → component state)
    // ────────────────────────────────────────────────────────────────────────

    private eventHandler(event: RdioScannerEvent): void {
        // Legacy unlock-code auth — only when user-registration is OFF.
        if ('auth' in event && event.auth && !this.userRegistrationEnabled) {
            const password = this.rdioScannerService.readPin();
            if (password) {
                if (this.lastStoredPin !== password) { this.lastStoredPin = password; this.storedPinAttempts = 0; }
                if (this.storedPinAttempts < 3) {
                    this.storedPinAttempts++;
                    this.authForm.get('password')?.setValue(password);
                    this.rdioScannerService.authenticate(password);
                } else {
                    this.rdioScannerService.clearPin();
                    this.lastStoredPin = null;
                    this.storedPinAttempts = 0;
                    this.auth = true;
                    this.authForm.reset();
                    if (this.authForm.disabled) this.authForm.enable();
                }
            } else {
                this.auth = event.auth;
                this.authForm.reset();
                if (this.authForm.disabled) this.authForm.enable();
            }
        }

        if ('call' in event) {
            if (this.call) {
                // Move finished call into history.
                const finished = this.call;
                if (finished?.id != null && !this.callHistoryStore.find(c => c?.id === finished.id)) {
                    this.callHistoryStore.unshift(finished);
                    this.pruneCallHistoryStore();
                }
                this.call = undefined;
                this.callPrevious = undefined;
                this.selectedHistoryCall = undefined;
                this.callUnit = '';
                this.avoided = this.delayed = this.patched = false;
                this.isFavorite = false;
            }
            if (event.call) {
                this.call = event.call;
                this.selectedHistoryCall = this.call;
                this.updateLiveCallInStore(this.call);
            }
            this.updateScanningAnimation();
        }

        if ('config' in event) {
            this.config = event.config;
            this.branding = this.config?.branding ?? '';
            this.titleService.setTitle(`TLR-${this.branding.trim() || 'ThinLine Radio'}`);
            this.email = this.config?.email ?? '';
            // Prefer the running server's version over the client's stamped
            // build version, which can drift between releases.
            if (this.config?.version) {
                this.version = this.config.version;
            }
            this.timeFormat = this.config?.time12hFormat ? 'h:mm a' : 'HH:mm';
            this.userRegistrationEnabled = this.config?.options?.userRegistrationEnabled ?? false;

            // An open tile the new config hides falls back to the board (expandedTile).
            if (this.showIncidentMapTab) {
                this.incidentsService.prefetchDefault24h(this.rdioScannerService.readPin() || undefined);
            }
            this.openLinkedIncident();
            this.cdr.markForCheck();
            this.cdr.detectChanges();

            if (!this.userRegistrationEnabled) {
                const password = this.authForm.get('password')?.value;
                if (password) {
                    this.rdioScannerService.savePin(password);
                    this.authForm.reset();
                }
            }

            this.auth = false;
            this.lastStoredPin = null;
            this.storedPinAttempts = 0;
            this.authForm.reset();
            if (this.authForm.enabled) this.authForm.disable();

            // Re-check subscription whenever config changes.
            this.subscriptionChecked = false;
            if (!this.subscriptionCheckInProgress) {
                setTimeout(() => {
                    this.checkSubscriptionStatus();
                    setTimeout(() => this.cdr.detectChanges(), 100);
                }, 100);
            }
        }

        if ('error' in event && event.error && this.viewActive) {
            this.matSnackBar.open(event.error, 'Close', { duration: 5000, panelClass: ['error-snackbar'] });
        }

        if ('expired' in event && event.expired === true) {
            this.subscriptionActive = false;
            this.subscriptionChecked = false;
            this.showCheckout = false;
            this.authForm.get('password')?.setErrors({ expired: true });
            this.cdr.detectChanges();
            if (this.config) this.checkSubscriptionStatus();
        }

        if ('holdSys' in event)   this.holdSys = event.holdSys || false;
        if ('holdTg' in event)    this.holdTg = event.holdTg || false;
        if ('linked' in event)    this.linked = event.linked || false;
        if ('listeners' in event) this.listeners = event.listeners || 0;
        if ('queue' in event)     this.callQueue = event.queue || 0;
        if ('map' in event)       { this.map = event.map || {}; this.updateScanningAnimation(); }
        if ('pause' in event)     { this.livefeedPaused = event.pause || false; this.updateScanningAnimation(); }

        if ('time' in event && typeof event.time === 'number') {
            // Live audio is playing — refresh the source-unit display.
            this.refreshCallUnitForCurrentTime(event.time);
        }

        if ('tooMany' in event && event.tooMany === true) {
            this.authForm.get('password')?.setErrors({ tooMany: true });
        }

        if ('livefeedMode' in event && event.livefeedMode) {
            this.livefeedOffline = event.livefeedMode === RdioScannerLivefeedMode.Offline;
            this.livefeedOnline  = event.livefeedMode === RdioScannerLivefeedMode.Online;
            this.playbackMode    = event.livefeedMode === RdioScannerLivefeedMode.Playback;
            this.updateScanningAnimation();
            return;
        }

        this.updateCallFlags();
    }

    // ────────────────────────────────────────────────────────────────────────
    // PRIVATE UTILITIES
    // ────────────────────────────────────────────────────────────────────────

    /** Resolves the active source-unit label for the live call as audio progresses. */
    private refreshCallUnitForCurrentTime(time: number): void {
        if (!this.call) return;

        if (Array.isArray(this.call.sources) && this.call.sources.length) {
            const source = this.call.sources.reduce(
                (p, v) => (v.pos || 0) <= time ? v : p,
                {} as { pos?: number; src?: number; tag?: string },
            );

            if (typeof source.src === 'number') {
                this.callUnit = formatUnitDisplay(this.call.systemData?.units, source.src, source.tag);
            }
        } else if (typeof this.call.source === 'number') {
            this.callUnit = formatUnitDisplay(this.call.systemData?.units, this.call.source);
        }

        this.updateCallFlags();
    }

    /** Recompute avoided / delayed / patched flags for the active or just-finished call. */
    private updateCallFlags(): void {
        const call = this.call || this.callPrevious;
        if (!call) {
            this.avoided = this.delayed = this.patched = false;
            return;
        }
        this.delayed = !!call.delayed;
        if (this.rdioScannerService.isPatched(call)) {
            this.avoided = false;
            this.patched = true;
        } else {
            this.avoided = this.rdioScannerService.isAvoided(call);
            this.patched = false;
        }
    }

    /** True if `display` is a tag, src number, or resolved unit label belonging to `call`. */
    private displayStringBelongsToCall(call: RdioScannerCall, display: string): boolean {
        const norm = display.trim();
        if (!norm || norm === '0') return false;
        if (Array.isArray(call.sources)) {
            for (const s of call.sources) {
                if (typeof s.src === 'number') {
                    if (norm === String(s.src)) return true;
                    if (norm === resolveUnitLabel(call.systemData?.units, s.src)) return true;
                    if (norm === formatUnitDisplay(call.systemData?.units, s.src, s.tag)) return true;
                }
                if (typeof s.tag === 'string' && s.tag.trim() === norm) return true;
            }
        }
        if (typeof call.source === 'number'
            && (norm === String(call.source)
                || norm === resolveUnitLabel(call.systemData?.units, call.source)
                || norm === formatUnitDisplay(call.systemData?.units, call.source))) {
            return true;
        }
        return false;
    }

    private isAfsSystem(call: RdioScannerCall): boolean {
        return call.systemData?.type === 'provoice' || call.talkgroupData?.type === 'provoice';
    }

    private formatAfs(n: number): string {
        return `${(n >> 7 & 15).toString().padStart(2, '0')}-${(n >> 3 & 15).toString().padStart(2, '0')}${n & 7}`;
    }

    private syncClock(): void {
        this.clockTimer?.unsubscribe();
        this.clock = new Date();
        this.clockTimer = timer(1000 * (60 - this.clock.getSeconds())).subscribe(() => this.syncClock());
    }

    private refreshCallsLastHour(): void {
        const cutoff = Date.now() - 60 * 60 * 1000;
        this.callsLastHour = this.callHistoryStore.filter(c => {
            if (!c?.dateTime) return false;
            return new Date(c.dateTime).getTime() >= cutoff;
        });
    }

    private pruneCallHistoryStore(): void {
        const cutoff = Date.now() - 2 * 60 * 60 * 1000;
        this.callHistoryStore = this.callHistoryStore.filter(c => {
            const t = c?.dateTime ? new Date(c.dateTime).getTime() : 0;
            return t >= cutoff;
        });
        if (this.callHistoryStore.length > 400) this.callHistoryStore = this.callHistoryStore.slice(0, 400);
        this.refreshCallsLastHour();
    }

    private updateLiveCallInStore(live: RdioScannerCall): void {
        if (live?.id == null) return;
        const i = this.callHistoryStore.findIndex(c => c?.id === live.id);
        if (i >= 0) {
            this.callHistoryStore[i] = { ...this.callHistoryStore[i], ...live };
            this.refreshCallsLastHour();
        }
    }

    private playCallFromHistoryEntry(
        entry: RdioScannerCall | undefined,
        options?: { preserveQueue?: boolean },
    ): void {
        if (!entry) return;
        const d = entry.audio?.data;
        const hasAudio = Array.isArray(d) ? d.length > 0 : false;
        if (hasAudio) {
            this.rdioScannerService.play(entry);
        } else if (entry.id != null) {
            this.rdioScannerService.loadAndPlay(entry.id, options);
        } else {
            this.rdioScannerService.beep(RdioScannerBeepStyle.Denied);
        }
    }

    private checkAutoStartLivefeed(): void {
        setTimeout(async () => {
            if (!this.isUserAuthenticated) return;
            // Only the currently visible view should initiate auto-livefeed, otherwise
            // both mounted views would race to start the singleton service.
            if (!this.viewActive) return;

            this.settingsService.shouldAutoStartLivefeed().subscribe({
                next: async (shouldAutoStart) => {
                    if (shouldAutoStart && this.livefeedOffline) {
                        await this.rdioScannerService.ensureAudioReady();
                        setTimeout(() => {
                            this.rdioScannerService.beep(RdioScannerBeepStyle.Activate);
                            this.rdioScannerService.livefeed();
                        }, 100);
                    }
                },
                error: (err) => console.error('Error checking auto-start livefeed:', err),
            });
        }, 2000);
    }
}
