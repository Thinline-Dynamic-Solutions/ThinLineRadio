/*
 * *****************************************************************************
 * Copyright (C) 2025 Thinline Dynamic Solutions
 *
 * This program is free software: you can redistribute it and/or modify
 * it under the terms of the GNU General Public License as published by
 * the Free Software Foundation, either version 3 of the License, or
 * (at your option) any later version.
 *
 * This program is distributed in the hope that it will be useful,
 * but WITHOUT ANY WARRANTY; without even the implied warranty of
 * MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
 * GNU General Public License for more details.
 *
 * You should have received a copy of the GNU General Public License
 * along with this program.  If not, see <http://www.gnu.org/licenses/>
 * ****************************************************************************
 */

import { Component, OnDestroy, OnInit, ChangeDetectionStrategy, ChangeDetectorRef } from '@angular/core';
import { FormBuilder, FormGroup, Validators } from '@angular/forms';
import { MatSnackBar } from '@angular/material/snack-bar';
import { Subscription, concat } from 'rxjs';
import { toArray } from 'rxjs/operators';
import { HttpClient, HttpHeaders } from '@angular/common/http';
import { RdioScannerService } from '../rdio-scanner.service';
import { SettingsService } from './settings.service';
import { TagColorService, TagColorConfig } from '../tag-color.service';
import { AlertSoundService, AlertSound } from '../alert-sound.service';
import { WeatherAlertTickerBridgeService } from '../weather/weather-alert-ticker-bridge.service';
import { WeatherAlertTtsService } from '../weather/weather-alert-tts.service';
import { AlertsService } from '../alerts/alerts.service';
import { RdioScannerAlertPreference } from '../rdio-scanner';
import { APP_FONTS } from '../app-font.util';
import { AppFontService } from '../app-font.service';
import { AppAccentService } from '../app-accent.service';
import { DEFAULT_UI_ACCENT, UI_ACCENT_PRESETS, normalizeUIAccentColor } from '../app-accent.util';
import { serverErrorText } from '../bundle-picker/bundle-picker.component';
import { PlanChangePreview, PlanChangeRow, ReplaceablePlan } from '../plan-review/plan-review.component';

export type SettingsTab = 'audio' | 'appearance' | 'account';
export type AudioSection = 'livefeed' | 'alerts';

@Component({
    selector: 'rdio-scanner-settings',
    styleUrls: ['./settings.component.scss'],
    templateUrl: './settings.component.html',
    changeDetection: ChangeDetectionStrategy.Eager,
    standalone: false
})
export class RdioScannerSettingsComponent implements OnDestroy, OnInit {
    settingsTab: SettingsTab = 'audio';
    audioSection: AudioSection = 'livefeed';

    settings: any = {};
    availableTags: string[] = [];
    tagColors: TagColorConfig = {};
    availableColors: Array<{name: string, value: string}> = [];
    private tagColorsSubscription?: Subscription;
    tagsExpanded: boolean = false;
    livefeedBacklogMinutes: number = 0;
    autoLivefeed: boolean = false;
    isPWA: boolean = false;
    alertSound: string = 'alert';
    weatherAlertSoundEnabled = false;
    weatherAlertSound: string = 'alert';
    weatherAlertTtsEnabled = false;
    ttsSupported = true;
    availableAlertSounds: AlertSound[] = [];
    
    // Font selection
    appFont: string = 'Roboto';
    availableFonts = APP_FONTS;

    accentUsesSiteDefault = true;
    uiAccentColor = DEFAULT_UI_ACCENT;
    readonly accentPresets = UI_ACCENT_PRESETS;

    // Per-channel sounds
    channelPreferences: RdioScannerAlertPreference[] = [];
    loadingChannelSounds: boolean = false;
    savingChannelSound: Set<string> = new Set();
    expandedSystems: Set<number> = new Set();
    expandedTags: Set<string> = new Set();

    // Account info
    accountInfo: any = null;
    loadingAccount: boolean = false;

    /** Paired to Central Management / AlertPage — hide local account mutation UI. */
    cmMode = false;
    cmPortalUrl = '';
    openingCMAccount = false;
    
    // Subscription management
    config: any = null;
    showCheckout: boolean = false;
    showChangeSubscription: boolean = false;
    userEmail: string = '';
    currentPriceId: string | null = null;

    // Forms
    emailForm: FormGroup;
    passwordForm: FormGroup;
    emailVerificationForm: FormGroup;
    passwordVerificationForm: FormGroup;
    updatingEmail: boolean = false;
    updatingPassword: boolean = false;
    
    // Email change verification state
    emailChangeVerified: boolean = false;
    requestingVerification: boolean = false;
    verificationCodeSent: boolean = false;
    verifyingCode: boolean = false;
    emailChangeCode: string = '';
    
    // Password change verification state
    passwordChangeVerified: boolean = false;
    requestingPasswordVerification: boolean = false;
    passwordVerificationCodeSent: boolean = false;
    verifyingPasswordCode: boolean = false;
    passwordChangeCode: string = '';

    constructor(
        private rdioScannerService: RdioScannerService,
        private settingsService: SettingsService,
        private tagColorService: TagColorService,
        private alertSoundService: AlertSoundService,
        private alertsService: AlertsService,
        private appFontService: AppFontService,
        private appAccentService: AppAccentService,
        private http: HttpClient,
        private fb: FormBuilder,
        private snackBar: MatSnackBar,
        private weatherAlertTickerBridge: WeatherAlertTickerBridgeService,
        private weatherAlertTtsService: WeatherAlertTtsService,
        private cdr: ChangeDetectorRef,
    ) {
        this.ttsSupported = this.weatherAlertTtsService.isSupported();
        this.emailForm = this.fb.group({
            newEmail: ['', [Validators.required, Validators.email]],
            password: ['', [Validators.required]],
            code: ['', [Validators.required]], // Email change verification code
        });

        this.emailVerificationForm = this.fb.group({
            code: ['', [Validators.required, Validators.pattern(/^\d{6}$/)]],
        });

        this.passwordVerificationForm = this.fb.group({
            code: ['', [Validators.required, Validators.pattern(/^\d{6}$/)]],
        });

        this.passwordForm = this.fb.group({
            currentPassword: ['', [Validators.required]],
            newPassword: ['', [Validators.required, Validators.minLength(6)]],
            confirmPassword: ['', [Validators.required]],
            code: ['', [Validators.required]], // Password change verification code
        }, { validators: this.passwordMatchValidator });
    }

    ngOnInit(): void {
        this.checkIfPWA();
        this.loadSettings();
        this.loadTagColors();
        this.loadCMMode();
        this.loadAccountInfo();
        this.loadConfig();
        this.loadAlertSounds();
        this.loadChannelPreferences();
    }

    private loadCMMode(): void {
        this.http.get<any>('/api/registration-settings').subscribe({
            next: (settings) => {
                this.cmMode = !!settings?.centralManagementEnabled;
                this.cmPortalUrl = settings?.centralManagementPortalUrl || '';
                this.cdr.markForCheck();
            },
            error: () => {
                this.cmMode = false;
                this.cmPortalUrl = '';
            },
        });
    }

    openCMManageAccount(): void {
        const pin = this.getPin();
        if (!pin) {
            this.snackBar.open('Sign in to manage your AlertPage account.', 'OK', { duration: 4000 });
            return;
        }
        this.openingCMAccount = true;
        this.http.post<{ url?: string; portalUrl?: string }>(
            '/api/cm-auth/manage-account',
            {},
            { headers: this.getAuthHeaders() },
        ).subscribe({
            next: (res) => {
                this.openingCMAccount = false;
                const url = (res?.url || res?.portalUrl || this.cmPortalUrl || '').trim();
                if (!url) {
                    this.snackBar.open('Unable to open AlertPage account.', 'OK', { duration: 4000 });
                    this.cdr.markForCheck();
                    return;
                }
                window.open(url, '_blank', 'noopener,noreferrer');
                this.cdr.markForCheck();
            },
            error: (err) => {
                this.openingCMAccount = false;
                // Older AlertPage builds may not have /api/tlr/user-sso yet — open the portal account page.
                const fallback = (this.cmPortalUrl || '').replace(/\/+$/, '');
                if (fallback) {
                    window.open(`${fallback}/account-settings`, '_blank', 'noopener,noreferrer');
                    this.cdr.markForCheck();
                    return;
                }
                const body = err?.error;
                const msg = (typeof body === 'string' ? body : (body?.error || body?.message || ''))
                    .toString()
                    .trim() || 'Unable to open AlertPage account.';
                this.snackBar.open(msg, 'OK', { duration: 5000 });
                this.cdr.markForCheck();
            },
        });
    }

    setSettingsTab(tab: SettingsTab): void {
        this.settingsTab = tab;
    }

    setAudioSection(section: AudioSection): void {
        this.audioSection = section;
    }

    loadAlertSounds(): void {
        this.availableAlertSounds = this.alertSoundService.getAvailableSounds();
    }

    loadChannelPreferences(): void {
        const pin = this.getPin();
        if (!pin) return;
        this.loadingChannelSounds = true;
        this.alertsService.getPreferences(pin).subscribe({
            next: (prefs) => {
                this.channelPreferences = (prefs || []).filter(p => p.alertEnabled);
                this.loadingChannelSounds = false;
            },
            error: () => { this.loadingChannelSounds = false; },
        });
    }

    /** Loose numeric compare for refs/ids (same idea as mobile `sameNum` / JSON quirks). */
    private sameNum(a: unknown, b: unknown): boolean {
        if (a == null || b == null) return false;
        if (a === b) return true;
        const na = Number(a);
        const nb = Number(b);
        return !Number.isNaN(na) && !Number.isNaN(nb) && na === nb;
    }

    /**
     * Client listener config uses system.id / talkgroup.id as radio refs (systemRef / talkgroupRef).
     * API prefs also include internal DB ids (systemId, talkgroupId). Never fall back with ?? from
     * ref to DB id — that compares incompatible identifiers and mis-associates channels.
     */
    private prefMatchesSystem(pref: RdioScannerAlertPreference, system: any): boolean {
        const ref = pref.systemRef;
        if (ref !== undefined && ref !== null) {
            return this.sameNum(ref, system.id);
        }
        const dbSys = pref.systemId;
        if (dbSys !== undefined && dbSys !== null && system.systemId !== undefined && system.systemId !== null) {
            return this.sameNum(dbSys, system.systemId);
        }
        return false;
    }

    private findTalkgroupForPref(system: any, pref: RdioScannerAlertPreference): any | undefined {
        const tgs = system.talkgroups as any[] | undefined;
        if (!tgs?.length) return undefined;
        const ref = pref.talkgroupRef;
        if (ref !== undefined && ref !== null) {
            return tgs.find(
                (t: any) => this.sameNum(t.talkgroupRef, ref) || this.sameNum(t.id, ref),
            );
        }
        const dbTg = pref.talkgroupId;
        if (dbTg !== undefined && dbTg !== null) {
            return tgs.find((t: any) => this.sameNum(t.talkgroupId, dbTg));
        }
        return undefined;
    }

    private getSystemConfigByListenerId(systemListenerId: number): any | undefined {
        return (this.config?.systems as any[] | undefined)?.find((s: any) => s.id === systemListenerId);
    }

    /** Returns active channel preferences for a given system, sorted by talkgroup label */
    getChannelPrefsForSystem(systemListenerId: number): RdioScannerAlertPreference[] {
        const system = this.getSystemConfigByListenerId(systemListenerId);
        if (!system) return [];
        return this.channelPreferences.filter(p => this.prefMatchesSystem(p, system));
    }

    /** Returns all unique systems that have at least one active channel preference */
    getSystemsWithActivePrefs(): any[] {
        if (!this.config?.systems) return [];
        return (this.config.systems as any[]).filter(s =>
            this.channelPreferences.some(p => this.prefMatchesSystem(p, s))
        );
    }

    /** Label for a preference row; resolves talkgroup via ref or DB id like Alert Preferences. */
    getTalkgroupLabelForPref(system: any, pref: RdioScannerAlertPreference): string {
        const tg = this.findTalkgroupForPref(system, pref);
        if (tg) {
            return tg.label || tg.name || `Channel ${tg.talkgroupRef ?? tg.id}`;
        }
        const hint = pref.talkgroupRef ?? pref.talkgroupId;
        return hint !== undefined && hint !== null ? `Channel ${hint}` : 'Channel';
    }

    /**
     * Tone-set sound rows: only tone sets the user enabled for alerts when toneSetIds is non-empty;
     * otherwise all tone sets on the channel (same semantics as “leave unchecked for all” in Alert Preferences).
     * IDs are normalized (trim + lowercase) to match mobile app and avoid UUID/string mismatches.
     */
    getToneSetsForPref(pref: RdioScannerAlertPreference): any[] {
        if (!pref.toneAlerts) return [];
        const system = (this.config?.systems as any[] | undefined)?.find((s: any) => this.prefMatchesSystem(pref, s));
        if (!system) return [];
        const tg = this.findTalkgroupForPref(system, pref);
        const all = (tg?.toneSets as any[] | undefined) || [];
        const selected = pref.toneSetIds;
        if (!selected?.length) return all;
        const allow = new Set(
            selected
                .map((id) => String(id).trim().toLowerCase())
                .filter((s) => s.length > 0),
        );
        return all.filter((ts: any) => {
            const id = String(ts.id ?? '').trim().toLowerCase();
            return id.length > 0 && allow.has(id);
        });
    }

    /** Convert web sound name ('alert') to filename ('alert.wav') */
    soundNameToFilename(name: string): string {
        if (!name || name === 'none') return '';
        const sound = this.availableAlertSounds.find(s => s.name === name);
        if (!sound?.file) return '';
        // Extract filename from path: 'assets/sounds/alert.wav' → 'alert.wav'
        return sound.file.split('/').pop() || '';
    }

    /** Convert filename ('alert.wav') to web sound name ('alert') */
    filenameToSoundName(filename: string): string {
        if (!filename) return 'none';
        const base = filename.replace(/\.(wav|mp3|m4a)$/i, '').toLowerCase();
        const sound = this.availableAlertSounds.find(s => s.name === base || s.name === base.replace(/-/g, '_'));
        return sound?.name || 'none';
    }

    getChannelSoundName(pref: RdioScannerAlertPreference): string {
        return this.filenameToSoundName(pref.notificationSound || '');
    }

    getToneSetSoundName(pref: RdioScannerAlertPreference, toneSetId: string): string {
        return this.filenameToSoundName((pref.toneSetSounds || {})[toneSetId] || '');
    }

    setChannelSound(pref: RdioScannerAlertPreference, soundName: string): void {
        const filename = this.soundNameToFilename(soundName);
        pref.notificationSound = filename;
        if (soundName && soundName !== 'none') {
            this.alertSoundService.previewSound(soundName);
        }
        this.saveChannelPref(pref);
    }

    setToneSetSound(pref: RdioScannerAlertPreference, toneSetId: string, soundName: string): void {
        if (!pref.toneSetSounds) pref.toneSetSounds = {};
        const filename = this.soundNameToFilename(soundName);
        if (!filename) {
            delete pref.toneSetSounds[toneSetId];
        } else {
            pref.toneSetSounds[toneSetId] = filename;
        }
        if (soundName && soundName !== 'none') {
            this.alertSoundService.previewSound(soundName);
        }
        this.saveChannelPref(pref);
    }

    private saveChannelPref(pref: RdioScannerAlertPreference): void {
        const pin = this.getPin();
        if (!pin) return;
        const key = this.prefSavingKey(pref);
        this.savingChannelSound.add(key);
        // Send the full list so nothing else gets wiped
        this.alertsService.updatePreferences(this.channelPreferences, pin).subscribe({
            next: () => this.savingChannelSound.delete(key),
            error: () => {
                this.savingChannelSound.delete(key);
                this.snackBar.open('Failed to save sound setting', 'Close', { duration: 3000 });
            },
        });
    }

    isChannelSoundSaving(pref: RdioScannerAlertPreference): boolean {
        return this.savingChannelSound.has(this.prefSavingKey(pref));
    }

    /** Stable key for in-flight saves; prefer DB ids when present. */
    private prefSavingKey(pref: RdioScannerAlertPreference): string {
        if (pref.systemId != null && pref.talkgroupId != null) {
            return `db:${pref.systemId}:${pref.talkgroupId}`;
        }
        return `ref:${pref.systemRef ?? '?'}:${pref.talkgroupRef ?? '?'}`;
    }

    // ── Collapse helpers ──────────────────────────────────────────────────────

    toggleSystem(systemId: number): void {
        if (this.expandedSystems.has(systemId)) {
            this.expandedSystems.delete(systemId);
        } else {
            this.expandedSystems.add(systemId);
        }
    }

    isSystemExpanded(systemId: number): boolean {
        return this.expandedSystems.has(systemId);
    }

    toggleTag(key: string): void {
        if (this.expandedTags.has(key)) {
            this.expandedTags.delete(key);
        } else {
            this.expandedTags.add(key);
        }
    }

    isTagExpanded(key: string): boolean {
        return this.expandedTags.has(key);
    }

    // ── Tag-grouping helpers ──────────────────────────────────────────────────

    private getTalkgroupTagForPref(system: any, pref: RdioScannerAlertPreference): string {
        const tg = this.findTalkgroupForPref(system, pref);
        return tg?.tag || 'Untagged';
    }

    getTagsForSystem(systemId: number): string[] {
        const system = this.getSystemConfigByListenerId(systemId);
        if (!system) return [];
        const tags = new Set<string>();
        for (const pref of this.getChannelPrefsForSystem(systemId)) {
            tags.add(this.getTalkgroupTagForPref(system, pref));
        }
        return Array.from(tags).sort((a, b) => {
            if (a === 'Untagged') return 1;
            if (b === 'Untagged') return -1;
            return a.localeCompare(b);
        });
    }

    getChannelPrefsForSystemAndTag(systemId: number, tag: string): RdioScannerAlertPreference[] {
        const system = this.getSystemConfigByListenerId(systemId);
        if (!system) return [];
        return this.getChannelPrefsForSystem(systemId).filter(pref =>
            this.getTalkgroupTagForPref(system, pref) === tag
        );
    }

    checkIfPWA(): void {
        // Check if app is installed as PWA
        // Method 1: Check display-mode media query (works on most browsers)
        const isStandalone = window.matchMedia('(display-mode: standalone)').matches;
        // Method 2: Check if running in standalone mode (iOS Safari)
        const isIOSStandalone = (window.navigator as any).standalone === true;
        // Method 3: Check if running in fullscreen mode
        const isFullscreen = window.matchMedia('(display-mode: fullscreen)').matches;
        
        this.isPWA = isStandalone || isIOSStandalone || isFullscreen;
    }
    
    loadConfig(): void {
        // Prefer the already-loaded scanner config so checkout isn't gated on a
        // future websocket event (empty modal looks like Add does nothing).
        const existing = this.rdioScannerService.getConfig?.();
        if (existing) {
            this.config = existing;
        }
        this.rdioScannerService.event.subscribe((event: any) => {
            if (event.config) {
                this.config = event.config;
            }
        });
    }

    ngOnDestroy(): void {
        if (this.tagColorsSubscription) {
            this.tagColorsSubscription.unsubscribe();
        }
    }

    loadSettings(): void {
        this.settingsService.getSettings().subscribe({
            next: (settings) => {
                this.settings = settings || {};
                // Load livefeed backlog setting
                this.livefeedBacklogMinutes = this.settings.livefeedBacklogMinutes || 0;
                // Load auto livefeed setting
                this.autoLivefeed = this.settings.autoLivefeed || false;
                // Load alert sound setting
                this.alertSound = this.settings.alertSound || 'alert';
                this.weatherAlertSoundEnabled = !!this.settings.weatherAlertSoundEnabled;
                this.weatherAlertSound = this.settings.weatherAlertSound || 'alert';
                this.weatherAlertTtsEnabled = !!this.settings.weatherAlertTtsEnabled;
                // Load font setting
                this.appFont = this.settings.appFont || 'Roboto';
                this.appFontService.apply(this.appFont);
                this.loadAccentFromSettings();
            },
            error: (error) => {
                console.error('Error loading settings:', error);
                this.settings = {};
                this.livefeedBacklogMinutes = 0;
                this.autoLivefeed = false;
                this.alertSound = 'alert';
                this.weatherAlertSoundEnabled = false;
                this.weatherAlertSound = 'alert';
                this.weatherAlertTtsEnabled = false;
                this.appFont = 'Roboto';
            },
        });
    }

    loadTagColors(): void {
        // Get all available tags from the service
        this.availableTags = this.tagColorService.getAllTags();
        
        // Get available color options
        this.availableColors = this.tagColorService.getAvailableColors();
        
        // Subscribe to tag color updates
        this.tagColorsSubscription = this.tagColorService.getTagColors().subscribe({
            next: (colors) => {
                this.tagColors = colors;
                // Update available tags in case new ones were added
                this.availableTags = this.tagColorService.getAllTags();
            },
        });
        
        // Get current colors
        this.tagColors = this.tagColorService.getAllTagColors();
    }

    setTagColor(tag: string, color: string): void {
        this.tagColorService.setTagColor(tag, color);
        // Colors are automatically saved by TagColorService
    }

    resetTagColor(tag: string): void {
        this.tagColorService.resetTagColor(tag);
    }

    resetAllColors(): void {
        this.tagColorService.resetAllColors();
    }

    getColorFieldId(tag: string): string {
        const normalized = tag
            .toLowerCase()
            .replace(/[^a-z0-9]+/g, '-')
            .replace(/-+/g, '-')
            .replace(/^-|-$/g, '');

        return `color-${normalized || 'untagged'}`;
    }

    toggleTagsExpanded(): void {
        this.tagsExpanded = !this.tagsExpanded;
    }

    getSelectedColorValue(tag: string): string {
        const color = this.tagColorService.getTagColor(tag);
        return color === '#fff' ? '#ffffff' : color;
    }

    getSelectedColorName(tag: string): string {
        const colorValue = this.getSelectedColorValue(tag);
        const color = this.availableColors.find(c => c.value === colorValue);
        return color ? color.name : 'White';
    }

    saveSettings(): void {
        // Update settings with current values
        this.settings.livefeedBacklogMinutes = this.livefeedBacklogMinutes;
        this.settings.autoLivefeed = this.autoLivefeed;
        this.settings.alertSound = this.alertSound;
        this.settings.weatherAlertSoundEnabled = this.weatherAlertSoundEnabled;
        this.settings.weatherAlertSound = this.weatherAlertSound;
        this.settings.weatherAlertTtsEnabled = this.weatherAlertTtsEnabled;
        this.settings.appFont = this.appFont;
        this.settings.uiAccentColor = this.accentUsesSiteDefault ? '' : this.uiAccentColor;
        this.settingsService.saveSettings(this.settings).subscribe({
            next: () => {
                console.log('Settings saved successfully');
                this.snackBar.open('Settings saved successfully', 'Close', {
                    duration: 3000,
                });
            },
            error: (error) => {
                console.error('Error saving settings:', error);
                this.snackBar.open('Error saving settings', 'Close', {
                    duration: 3000,
                });
            },
        });
    }

    onBacklogChange(): void {
        // Auto-save when backlog setting changes
        this.saveSettings();
    }

    onAutoLivefeedChange(): void {
        // Auto-save when auto livefeed setting changes
        this.saveSettings();
    }

    onAlertSoundChange(): void {
        // Auto-save when alert sound changes
        this.saveSettings();
    }

    onWeatherAlertSoundChange(): void {
        this.saveSettings();
    }

    onWeatherAlertTtsChange(): void {
        this.saveSettings();
    }

    previewAlertSound(soundName: string): void {
        this.alertSoundService.previewSound(soundName);
    }

    previewWeatherAlertTts(): void {
        this.weatherAlertTtsService.speak(
            'Severe Thunderstorm Warning for your area. This is a sample of the weather alert reader.',
        );
    }

    testWeatherAlertTicker(): void {
        const played = this.weatherAlertTickerBridge.triggerTest(
            this.weatherAlertSoundEnabled,
            this.weatherAlertSound,
            this.weatherAlertTtsEnabled,
        );
        if (!played) {
            this.snackBar.open('Could not reach the header ticker. Try refreshing the page.', 'Close', {
                duration: 4000,
            });
            return;
        }
        this.snackBar.open('Test alert scrolling in the header ticker.', 'Close', {
            duration: 3000,
        });
    }
    
    onFontChange(): void {
        this.appFontService.apply(this.appFont);
        this.saveSettings();
    }

    getFontDisplayName(fontName: string): string {
        return this.availableFonts.find(f => f.name === fontName)?.displayName ?? fontName;
    }

    private loadAccentFromSettings(): void {
        const saved = typeof this.settings.uiAccentColor === 'string' ? this.settings.uiAccentColor.trim() : '';
        if (saved) {
            this.accentUsesSiteDefault = false;
            this.uiAccentColor = normalizeUIAccentColor(saved);
            this.appAccentService.setUserColor(this.uiAccentColor);
        } else {
            this.accentUsesSiteDefault = true;
            this.uiAccentColor = this.appAccentService.getSiteColor();
            this.appAccentService.setUserColor('');
        }
    }

    useSiteAccent(): void {
        this.accentUsesSiteDefault = true;
        this.uiAccentColor = this.appAccentService.getSiteColor();
        this.appAccentService.setUserColor('');
        this.saveSettings();
    }

    setAccentColor(value: string): void {
        this.accentUsesSiteDefault = false;
        this.uiAccentColor = normalizeUIAccentColor(value);
        this.appAccentService.setUserColor(this.uiAccentColor);
        this.saveSettings();
    }

    onAccentPickerInput(event: Event): void {
        const value = (event.target as HTMLInputElement | null)?.value;
        if (value) {
            this.setAccentColor(value);
        }
    }

    onAccentHexBlur(event: Event): void {
        const value = (event.target as HTMLInputElement | null)?.value;
        this.setAccentColor(value || this.appAccentService.getSiteColor());
    }

    private getAuthHeaders(): HttpHeaders {
        const pin = this.getPin();
        const headers = new HttpHeaders();
        if (pin) {
            return headers.set('Authorization', `Bearer ${pin}`);
        }
        return headers;
    }

    private getPin(): string | undefined {
        const pin = window?.localStorage?.getItem('rdio-scanner-pin');
        return pin ? window.atob(pin) : undefined;
    }

    loadAccountInfo(): void {
        this.loadingAccount = true;
        const pin = this.getPin();
        if (!pin) {
            this.loadingAccount = false;
            return;
        }

        const headers = this.getAuthHeaders();
        this.http.get<any>('/api/account', { 
            headers,
            params: { pin: encodeURIComponent(pin) }
        }).subscribe({
            next: (account) => {
                this.accountInfo = account;
                this.emailForm.patchValue({ newEmail: account.email });
                this.userEmail = account.email || '';
                // Store current subscription price ID if available
                this.currentPriceId = account.currentPriceId || null;
                this.seedTierPriceDefaults(account);
                this.loadingAccount = false;
            },
            error: (error) => {
                console.error('Error loading account info:', error);
                this.loadingAccount = false;
            },
        });
    }

    requestEmailChangeVerification(): void {
        this.requestingVerification = true;
        const pin = this.getPin();
        if (!pin) {
            this.snackBar.open('Please log in to change your email', 'Close', { duration: 3000 });
            this.requestingVerification = false;
            return;
        }

        const headers = this.getAuthHeaders();
        this.http.post<any>('/api/account/email/request-verification', {}, {
            headers,
            params: { pin: encodeURIComponent(pin) }
        }).subscribe({
            next: () => {
                this.snackBar.open('Verification code sent to your email', 'Close', { duration: 5000 });
                this.requestingVerification = false;
                this.verificationCodeSent = true;
            },
            error: (error) => {
                const message = error.error?.error || 'Failed to send verification code';
                this.snackBar.open(message, 'Close', { duration: 5000 });
                this.requestingVerification = false;
                this.verificationCodeSent = false;
            },
        });
    }

    verifyEmailChangeCode(): void {
        if (this.emailVerificationForm.invalid) {
            return;
        }

        this.verifyingCode = true;
        const pin = this.getPin();
        if (!pin) {
            this.snackBar.open('Please log in to verify your email', 'Close', { duration: 3000 });
            this.verifyingCode = false;
            return;
        }

        const headers = this.getAuthHeaders();
        this.http.post<any>('/api/account/email/verify-code', this.emailVerificationForm.value, {
            headers,
            params: { pin: encodeURIComponent(pin) }
        }).subscribe({
            next: (response) => {
                if (response.verified) {
                    this.emailChangeVerified = true;
                    this.emailChangeCode = this.emailVerificationForm.value.code;
                    this.emailForm.patchValue({ code: this.emailChangeCode });
                    this.verificationCodeSent = false; // Reset after successful verification
                    this.snackBar.open('Email verified. You can now change your email address.', 'Close', { duration: 5000 });
                }
                this.verifyingCode = false;
            },
            error: (error) => {
                const message = error.error?.error || 'Invalid verification code';
                this.snackBar.open(message, 'Close', { duration: 5000 });
                this.verifyingCode = false;
            },
        });
    }

    updateEmail(): void {
        if (this.emailForm.invalid) {
            return;
        }

        if (!this.emailChangeVerified) {
            this.snackBar.open('Please verify your current email first', 'Close', { duration: 3000 });
            return;
        }

        this.updatingEmail = true;
        const pin = this.getPin();
        if (!pin) {
            this.snackBar.open('Please log in to update your email', 'Close', { duration: 3000 });
            this.updatingEmail = false;
            return;
        }

        const formValue = this.emailForm.value;
        formValue.code = this.emailChangeCode; // Include verification code

        const headers = this.getAuthHeaders();
        this.http.post<any>('/api/account/email', formValue, {
            headers,
            params: { pin: encodeURIComponent(pin) }
        }).subscribe({
            next: (response) => {
                if (response.requiresVerification) {
                    this.snackBar.open('Email change initiated. Please check your new email for verification.', 'Close', { duration: 7000 });
                    // Reset forms and state
                    this.emailChangeVerified = false;
                    this.emailChangeCode = '';
                    this.emailForm.reset();
                    this.emailVerificationForm.reset();
                    // Reload account info
                    this.loadAccountInfo();
                } else {
                    this.snackBar.open('Email updated successfully', 'Close', { duration: 3000 });
                    this.accountInfo.email = response.email;
                    this.emailForm.reset({ newEmail: response.email });
                    this.emailChangeVerified = false;
                    this.emailChangeCode = '';
                }
                this.updatingEmail = false;
            },
            error: (error) => {
                const message = error.error?.error || 'Failed to update email';
                this.snackBar.open(message, 'Close', { duration: 5000 });
                this.updatingEmail = false;
            },
        });
    }

    requestPasswordChangeVerification(): void {
        this.requestingPasswordVerification = true;
        const pin = this.getPin();
        if (!pin) {
            this.snackBar.open('Please log in to change your password', 'Close', { duration: 3000 });
            this.requestingPasswordVerification = false;
            return;
        }

        const headers = this.getAuthHeaders();
        this.http.post<any>('/api/account/password/request-verification', {}, {
            headers,
            params: { pin: encodeURIComponent(pin) }
        }).subscribe({
            next: () => {
                this.snackBar.open('Verification code sent to your email', 'Close', { duration: 5000 });
                this.requestingPasswordVerification = false;
                this.passwordVerificationCodeSent = true;
            },
            error: (error) => {
                const message = error.error?.error || 'Failed to send verification code';
                this.snackBar.open(message, 'Close', { duration: 5000 });
                this.requestingPasswordVerification = false;
                this.passwordVerificationCodeSent = false;
            },
        });
    }

    verifyPasswordChangeCode(): void {
        if (this.passwordVerificationForm.invalid) {
            return;
        }

        this.verifyingPasswordCode = true;
        const pin = this.getPin();
        if (!pin) {
            this.snackBar.open('Please log in to verify your password change', 'Close', { duration: 3000 });
            this.verifyingPasswordCode = false;
            return;
        }

        const headers = this.getAuthHeaders();
        this.http.post<any>('/api/account/password/verify-code', this.passwordVerificationForm.value, {
            headers,
            params: { pin: encodeURIComponent(pin) }
        }).subscribe({
            next: (response) => {
                if (response.verified) {
                    this.passwordChangeVerified = true;
                    this.passwordChangeCode = this.passwordVerificationForm.value.code;
                    this.passwordForm.patchValue({ code: this.passwordChangeCode });
                    this.snackBar.open('Email verified. You can now change your password.', 'Close', { duration: 5000 });
                }
                this.verifyingPasswordCode = false;
            },
            error: (error) => {
                const message = error.error?.error || 'Invalid verification code';
                this.snackBar.open(message, 'Close', { duration: 5000 });
                this.verifyingPasswordCode = false;
            },
        });
    }

    updatePassword(): void {
        if (this.passwordForm.invalid) {
            return;
        }

        if (!this.passwordChangeVerified) {
            this.snackBar.open('Please verify your email first', 'Close', { duration: 3000 });
            return;
        }

        this.updatingPassword = true;
        const pin = this.getPin();
        if (!pin) {
            this.snackBar.open('Please log in to update your password', 'Close', { duration: 3000 });
            this.updatingPassword = false;
            return;
        }

        const { confirmPassword, ...passwordData } = this.passwordForm.value;
        passwordData.code = this.passwordChangeCode; // Include verification code
        const headers = this.getAuthHeaders();
        this.http.post<any>('/api/account/password', passwordData, {
            headers,
            params: { pin: encodeURIComponent(pin) }
        }).subscribe({
            next: () => {
                this.snackBar.open('Password updated successfully', 'Close', { duration: 3000 });
                this.passwordForm.reset();
                this.passwordChangeVerified = false;
                this.passwordChangeCode = '';
                this.passwordVerificationCodeSent = false;
                this.passwordVerificationForm.reset();
                this.updatingPassword = false;
            },
            error: (error) => {
                const message = error.error?.error || 'Failed to update password';
                this.snackBar.open(message, 'Close', { duration: 5000 });
                this.updatingPassword = false;
            },
        });
    }

    openBillingPortal(): void {
        const pin = this.getPin();
        if (!pin) {
            this.snackBar.open('Please log in to manage billing', 'Close', { duration: 3000 });
            return;
        }

        const headers = this.getAuthHeaders();
        const returnUrl = window.location.href;
        this.http.post<any>('/api/billing/portal', { returnUrl }, {
            headers,
            params: { pin: encodeURIComponent(pin) }
        }).subscribe({
            next: (response) => {
                if (response.url) {
                    window.location.href = response.url;
                } else {
                    this.snackBar.open('Failed to open billing portal', 'Close', { duration: 3000 });
                }
            },
            error: (error) => {
                const message = error.error?.error || 'Failed to open billing portal';
                this.snackBar.open(message, 'Close', { duration: 5000 });
            },
        });
    }
    
    /**
     * The linked subscription still bills but its last payment failed
     * (past_due or unpaid). Plan changes and checkout are refused until the
     * invoice is paid, so the page offers the billing portal instead.
     */
    paymentProblem(): boolean {
        const s = this.accountInfo?.subscriptionStatus;
        return !!this.accountInfo?.stripeSubscriptionId && !!this.accountInfo?.stripeCustomerId
            && (s === 'past_due' || s === 'unpaid');
    }

    openCheckout(): void {
        if (!this.accountInfo?.email) {
            this.snackBar.open('Unable to get your email address', 'Close', { duration: 3000 });
            return;
        }
        if (!this.ensureCheckoutConfig()) {
            return;
        }
        this.userEmail = this.accountInfo.email;
        this.checkoutItems = this.buildUnpaidCheckoutItems();
        if (!this.checkoutItems?.length && !(this.accountInfo.pricingOptions?.length > 0)) {
            this.snackBar.open('No unpaid plans available to subscribe. Contact support if this persists.', 'Close', { duration: 5000 });
            return;
        }
        this.showCheckout = true;
        this.showChangeSubscription = false;
    }

    /** Build multi-tier checkout items from unpaid self-billable memberships. */
    private buildUnpaidCheckoutItems(): {
        groupId: number;
        priceId: string;
        name?: string;
        label?: string;
        amount?: string;
    }[] | null {
        const unpaid = this.accountInfo?.unpaidCheckoutItems as any[] | undefined;
        const memberships = this.accountInfo?.memberships as any[] | undefined;
        const sources = (unpaid?.length ? unpaid : memberships?.filter((m: any) =>
            m.billingEnabled && m.selfBillable && !m.paid && m.pricingOptions?.length
        )) || [];
        if (!sources.length) {
            return null;
        }
        const items: {
            groupId: number;
            priceId: string;
            name?: string;
            label?: string;
            amount?: string;
        }[] = [];
        for (const src of sources) {
            const opts = src.pricingOptions || [];
            const selectedId = this.selectedTierPrice?.[src.groupId];
            const opt = opts.find((o: any) => o.priceId === selectedId) || opts[0];
            if (!opt?.priceId) {
                continue;
            }
            items.push({
                groupId: src.groupId,
                priceId: opt.priceId,
                name: src.name,
                label: opt.label,
                amount: opt.amount,
            });
        }
        return items.length ? items : null;
    }
    
    /**
     * The older "Change plan" flow replaces the subscription through a new
     * Checkout for one of the home tier's prices. It can't carry bundle items
     * or discounts, so it's only offered to listeners on a single regular
     * plan whose home tier still sells prices.
     */
    get canUseLegacyChangePlan(): boolean {
        const info = this.accountInfo;
        if (!info?.pricingOptions?.length) {
            return false;
        }
        return !(info.bundles || []).some((b: any) => (b.paidGroupIds || []).length || b.hasCeiling);
    }

    openChangeSubscription(): void {
        if (!this.accountInfo?.email) {
            this.snackBar.open('Unable to get your email address', 'Close', { duration: 3000 });
            return;
        }
        this.userEmail = this.accountInfo.email;
        this.showChangeSubscription = true;
        this.showCheckout = true; // Reuse the same checkout modal
    }

    /** Combined-checkout items when adding a tier / completing unpaid multi-tier signup. */
    checkoutItems: {
        groupId: number;
        priceId: string;
        name?: string;
        label?: string;
        amount?: string;
    }[] | null = null;
    addingTier = false;
    /** Price selection per available tier in the add picker (groupId -> priceId). */
    selectedTierPrice: { [groupId: number]: string } = {};
    /** Single available tier the user is adding (only one can be selected). */
    selectedAvailableTierId: number | null = null;

    /** Public tiers not sold through a bundle (bundle tiers have their own picker). */
    /** Memberships shown one per row: everything not held through a bundle. */
    get plainMemberships(): any[] {
        return (this.accountInfo?.memberships || []).filter((m: any) => !m.bundleId);
    }

    /**
     * Bundle memberships collapsed to one row per bundle, so a listener sees
     * "Custom Coverage" once instead of every county. Counties are edited in
     * the bundle picker; the row only offers removing the whole plan.
     */
    get bundleRows(): any[] {
        const memberships = this.accountInfo?.memberships || [];
        return (this.accountInfo?.bundles || [])
            .map((b: any) => {
                const held = memberships.filter((m: any) => m.bundleId === b.id);
                if (!held.length) {
                    return null;
                }
                const members = held.filter((m: any) => m.bundleRole !== 'ceiling');
                const detail = b.hasCeiling
                    ? (b.ceiling?.name || 'All Access')
                    : `${members.length} selected`;
                return {
                    bundle: b,
                    id: b.id,
                    name: b.name,
                    detail,
                    groupIds: held.map((m: any) => m.groupId),
                    isPrimary: held.some((m: any) => m.isPrimary),
                    paid: held.some((m: any) => m.paid),
                    unpaid: held.some((m: any) => m.billingEnabled && !m.paid),
                    removable: held.some((m: any) => m.selfBillable),
                };
            })
            .filter((r: any) => !!r);
    }

    /** Remove an entire bundle plan; ending the last paid plan shows the cancel warning. */
    removeBundle(row: any): void {
        if (this.isSubscribed && this.bundleHoldsAllPaid(row.id)) {
            this.openCancelWarning(() => this.doRemoveBundle(row));
            return;
        }
        if (!confirm(`Remove ${row.name}? You will lose access to its channels.`)) {
            return;
        }
        this.doRemoveBundle(row);
    }

    private doRemoveBundle(row: any): void {
        const pin = this.getPin();
        if (!pin) {
            return;
        }
        const headers = this.getAuthHeaders();
        const done = (canceled: boolean) => {
            this.snackBar.open(canceled ? 'Subscription canceled' : `${row.name} removed`, 'Close', { duration: 3000 });
            this.refreshAfterPlanChange(true);
        };
        const fail = (error: any) => {
            this.snackBar.open(serverErrorText(error) || `Failed to remove ${row.name}`, 'Close', { duration: 5000 });
            this.loadAccountInfo();
        };
        if (this.isSubscribed) {
            // Clearing the selection drops the bundle from the subscription
            // (and cancels it when nothing else is left).
            this.http.post<any>('/api/subscription/bundle', {
                bundleId: row.id,
                groupIds: [],
                ceiling: false,
                interval: row.bundle?.interval || '',
            }, { headers }).subscribe({
                next: (res: any) => done(!!res?.canceled),
                error: fail,
            });
            return;
        }
        // No live subscription: these memberships are unbilled, drop each one.
        concat(...row.groupIds.map((groupId: number) =>
            this.http.post<any>('/api/subscription/groups/remove', { groupId }, {
                headers,
                params: { pin: encodeURIComponent(pin) },
            }),
        )).pipe(toArray()).subscribe({
            next: () => done(false),
            error: fail,
        });
    }

    get plainAvailableTiers(): any[] {
        return (this.accountInfo?.availableTiers || []).filter((t: any) => !t.bundleId);
    }

    get accountPin(): string {
        return this.getPin() || '';
    }

    get isSubscribed(): boolean {
        const status = this.accountInfo?.subscriptionStatus;
        return !!this.accountInfo?.stripeSubscriptionId && (status === 'active' || status === 'trialing');
    }

    onBundleCheckout(items: { groupId: number; priceId: string; name?: string }[]): void {
        if (!this.ensureCheckoutConfig()) {
            return;
        }
        this.userEmail = this.accountInfo?.email || '';
        this.checkoutItems = items;
        this.showChangeSubscription = false;
        this.showCheckout = true;
    }

    /** Default each available/unpaid tier to its first plan so Add isn't stuck disabled. */
    private seedTierPriceDefaults(account: any): void {
        const available = (account?.availableTiers || []).filter((t: any) => !t.bundleId);
        for (const t of available) {
            if (t.billingEnabled && t.pricingOptions?.length && !this.selectedTierPrice[t.groupId]) {
                this.selectedTierPrice[t.groupId] = t.pricingOptions[0].priceId;
            }
        }
        for (const u of account?.unpaidCheckoutItems || []) {
            if (u.pricingOptions?.length && !this.selectedTierPrice[u.groupId]) {
                this.selectedTierPrice[u.groupId] = u.pricingOptions[0].priceId;
            }
        }
        // Pre-select the first available tier so Subscribe is one click away.
        if (available.length && (this.selectedAvailableTierId == null
            || !available.some((t: any) => t.groupId === this.selectedAvailableTierId))) {
            this.selectedAvailableTierId = available[0].groupId;
        }
    }

    selectAvailableTier(groupId: number): void {
        this.selectedAvailableTierId = groupId;
        const t = (this.accountInfo?.availableTiers || []).find((x: any) => x.groupId === groupId);
        if (t?.billingEnabled && t.pricingOptions?.length && !this.selectedTierPrice[groupId]) {
            this.selectedTierPrice[groupId] = t.pricingOptions[0].priceId;
        }
    }

    setTierPrice(groupId: number, priceId: string): void {
        this.selectedAvailableTierId = groupId;
        this.selectedTierPrice[groupId] = priceId;
    }

    canAddSelectedTier(): boolean {
        if (this.addingTier || this.selectedAvailableTierId == null) {
            return false;
        }
        const t = (this.accountInfo?.availableTiers || []).find(
            (x: any) => x.groupId === this.selectedAvailableTierId
        );
        if (!t) {
            return false;
        }
        return !t.billingEnabled || !!this.selectedTierPrice[t.groupId];
    }

    addSelectedTier(): void {
        if (!this.canAddSelectedTier() || this.selectedAvailableTierId == null) {
            this.snackBar.open('Select one tier and a plan first', 'Close', { duration: 3000 });
            return;
        }
        const groupId = this.selectedAvailableTierId;
        this.addTier(groupId, this.selectedTierPrice[groupId]);
    }

    private ensureCheckoutConfig(): boolean {
        if (!this.config) {
            const existing = this.rdioScannerService.getConfig?.();
            if (existing) {
                this.config = existing;
            }
        }
        if (!this.config?.options?.stripePublishableKey) {
            this.snackBar.open(
                'Billing is still loading. Wait a moment and try again, or refresh the page.',
                'Close',
                { duration: 5000 }
            );
            return false;
        }
        return true;
    }

    /** Add a public tier. Paid tiers with an active subscription are added
     *  server-side with proration; otherwise a combined checkout is shown. */
    /** Regular paid plans the listener holds, which a bundle change can replace. */
    get replaceablePlans(): ReplaceablePlan[] {
        return (this.accountInfo?.memberships || [])
            .filter((m: any) => m.paid && !m.bundleId)
            .map((m: any) => ({ groupId: m.groupId, name: m.name }));
    }

    /** Adding a paid tier to a live subscription waits here for review. */
    tierReview: {
        groupId: number;
        priceId: string;
        rows: PlanChangeRow[];
        preview: PlanChangePreview | null;
        restartPreview: PlanChangePreview | null;
        restart: boolean;
        loading: boolean;
        error: string;
    } | null = null;

    addTier(groupId: number, priceId?: string): void {
        const pin = this.getPin();
        if (!pin) {
            this.snackBar.open('Please log in to manage your subscription', 'Close', { duration: 3000 });
            return;
        }
        if (!this.isSubscribed) {
            this.doAddTier(groupId, priceId);
            return;
        }
        const tier = (this.accountInfo?.availableTiers || []).find((t: any) => t.groupId === groupId);
        const review = {
            groupId,
            priceId: priceId || '',
            rows: [{ label: 'Adding', names: [tier?.name || 'this tier'] }],
            preview: null as PlanChangePreview | null,
            restartPreview: null as PlanChangePreview | null,
            restart: false,
            loading: true,
            error: '',
        };
        this.tierReview = review;
        this.http.post<any>('/api/subscription/groups/add', { groupId, priceId: priceId || '', preview: true }, {
            headers: this.getAuthHeaders(),
            params: { pin: encodeURIComponent(pin) },
        }).subscribe({
            next: (res) => {
                if (this.tierReview !== review) {
                    return;
                }
                if (res?.preview) {
                    review.loading = false;
                    review.preview = res.preview;
                    review.restartPreview = res.restartPreview || null;
                } else {
                    // Free tier, or no live subscription after all: nothing to review.
                    this.tierReview = null;
                    this.doAddTier(groupId, priceId);
                }
            },
            error: (err) => {
                if (this.tierReview !== review) {
                    return;
                }
                review.loading = false;
                review.error = serverErrorText(err) || 'Could not work out the price of this change.';
            },
        });
    }

    /** A switch between monthly and annual billing waiting for review. */
    intervalReview: {
        to: string;
        rows: PlanChangeRow[];
        preview: PlanChangePreview | null;
        loading: boolean;
        error: string;
    } | null = null;
    switchingInterval = false;

    intervalLabel(interval: string): string {
        return interval === 'year' ? 'Annual' : interval === 'month' ? 'Monthly' : interval;
    }

    startIntervalSwitch(): void {
        const sw = this.accountInfo?.intervalSwitch;
        const pin = this.getPin();
        if (!sw?.available || !pin) {
            return;
        }
        const review = {
            to: sw.to,
            rows: [{ label: 'Billing', names: [`${this.intervalLabel(sw.current)} → ${this.intervalLabel(sw.to)}`] }],
            preview: null as PlanChangePreview | null,
            loading: true,
            error: '',
        };
        this.intervalReview = review;
        this.http.post<any>('/api/subscription/interval', { interval: sw.to, preview: true }, {
            headers: this.getAuthHeaders(),
            params: { pin: encodeURIComponent(pin) },
        }).subscribe({
            next: (res) => {
                if (this.intervalReview !== review) {
                    return;
                }
                review.loading = false;
                review.preview = res?.preview || null;
                if (!review.preview) {
                    review.error = 'Could not work out the price of this change.';
                }
            },
            error: (err) => {
                if (this.intervalReview !== review) {
                    return;
                }
                review.loading = false;
                review.error = serverErrorText(err) || 'Could not work out the price of this change.';
            },
        });
    }

    confirmIntervalSwitch(): void {
        const r = this.intervalReview;
        const pin = this.getPin();
        if (!r?.preview || !pin) {
            return;
        }
        this.switchingInterval = true;
        this.http.post<any>('/api/subscription/interval', { interval: r.to }, {
            headers: this.getAuthHeaders(),
            params: { pin: encodeURIComponent(pin) },
        }).subscribe({
            next: () => {
                this.switchingInterval = false;
                this.intervalReview = null;
                this.snackBar.open(`Switched to ${this.intervalLabel(r.to).toLowerCase()} billing`, 'Close', { duration: 3000 });
                this.refreshAfterPlanChange(true);
            },
            error: (err) => {
                this.switchingInterval = false;
                if (this.intervalReview) {
                    this.intervalReview.error = serverErrorText(err) || 'Failed to change your billing period';
                }
            },
        });
    }

    dismissIntervalReview(): void {
        if (!this.switchingInterval) {
            this.intervalReview = null;
        }
    }

    confirmTierReview(): void {
        const r = this.tierReview;
        if (!r?.preview) {
            return;
        }
        const restart = r.restart && !!r.restartPreview;
        this.doAddTier(r.groupId, r.priceId, restart ? 0 : r.preview.prorationDate, restart);
    }

    dismissTierReview(): void {
        if (!this.addingTier) {
            this.tierReview = null;
        }
    }

    private doAddTier(groupId: number, priceId?: string, prorationDate = 0, restartCycle = false): void {
        const pin = this.getPin();
        if (!pin) {
            return;
        }
        this.addingTier = true;
        const headers = this.getAuthHeaders();
        this.http.post<any>('/api/subscription/groups/add', { groupId, priceId: priceId || '', prorationDate, restartCycle }, {
            headers,
            params: { pin: encodeURIComponent(pin) },
        }).subscribe({
            next: (res) => {
                this.addingTier = false;
                this.tierReview = null;
                if (res.added) {
                    this.snackBar.open('Tier added to your subscription', 'Close', { duration: 3000 });
                    this.refreshAfterPlanChange(true);
                } else if (res.needsCheckout && priceId) {
                    if (!this.ensureCheckoutConfig()) {
                        return;
                    }
                    // No active subscription yet — complete Stripe Checkout for this one tier.
                    this.userEmail = this.accountInfo?.email || res.email || '';
                    const tier = (this.accountInfo?.availableTiers || []).find((t: any) => t.groupId === groupId);
                    const opt = (tier?.pricingOptions || []).find((o: any) => o.priceId === priceId);
                    this.checkoutItems = [{
                        groupId,
                        priceId,
                        name: tier?.name,
                        label: opt?.label,
                        amount: opt?.amount,
                    }];
                    this.showChangeSubscription = false;
                    this.showCheckout = true;
                } else {
                    this.snackBar.open('Could not start checkout for that tier', 'Close', { duration: 5000 });
                }
            },
            error: (error) => {
                this.addingTier = false;
                if (this.tierReview) {
                    // Keep the review open so the listener sees why nothing changed.
                    this.tierReview.error = serverErrorText(error) || 'Failed to add tier';
                    return;
                }
                this.snackBar.open(serverErrorText(error) || 'Failed to add tier', 'Close', { duration: 5000 });
            },
        });
    }

    /** Pending "cancel everything" warning; proceed runs the removal if confirmed. */
    cancelWarning: { proceed: () => void } | null = null;

    private paidMemberships(): any[] {
        return (this.accountInfo?.memberships || []).filter((m: any) => m.billingEnabled);
    }

    /** True when removing this group would leave the listener with no paid tiers. */
    isLastPaidTier(groupId: number): boolean {
        const paid = this.paidMemberships();
        return paid.length > 0 && paid.every((m: any) => m.groupId === groupId);
    }

    /** True when every paid tier the listener holds is part of this bundle. */
    bundleHoldsAllPaid(bundleId: string): boolean {
        const paid = this.paidMemberships();
        return paid.length > 0 && paid.every((m: any) => m.bundleId === bundleId);
    }

    /** A paid sole tier can be removed when a fallback tier will take its place. */
    canRemoveMembership(m: any): boolean {
        if (!m?.selfBillable) {
            return false;
        }
        const onlyTier = m.isPrimary && (this.accountInfo?.memberships?.length || 0) <= 1;
        return !onlyTier || (m.billingEnabled && !!this.accountInfo?.fallbackTierName);
    }

    get cancelEndsAt(): Date | null {
        const s = this.accountInfo?.subscriptionPeriodEnd;
        return s ? new Date(s * 1000) : null;
    }

    get cancelIsImmediate(): boolean {
        return !!this.accountInfo?.subscriptionTrialing || !this.cancelEndsAt;
    }

    openCancelWarning(proceed: () => void): void {
        this.cancelWarning = { proceed };
        this.cdr.markForCheck();
    }

    confirmCancelWarning(): void {
        const proceed = this.cancelWarning?.proceed;
        this.cancelWarning = null;
        this.cdr.markForCheck();
        if (proceed) {
            proceed();
        }
    }

    dismissCancelWarning(): void {
        this.cancelWarning = null;
        this.cdr.markForCheck();
    }

    /** Jump to a regular plan suggested in the cancel warning. */
    suggestPlan(groupId: number): void {
        this.cancelWarning = null;
        this.selectAvailableTier(groupId);
        this.cdr.markForCheck();
        setTimeout(() => document.querySelector('.add-tier')?.scrollIntoView({ behavior: 'smooth', block: 'center' }));
    }

    /** Remove a tier from the user's subscription (or membership for a free tier). */
    removeTier(groupId: number): void {
        if (this.isSubscribed && this.isLastPaidTier(groupId)) {
            this.openCancelWarning(() => this.doRemoveTier(groupId));
            return;
        }
        if (!confirm('Remove this tier? You will lose access to its channels.')) {
            return;
        }
        this.doRemoveTier(groupId);
    }

    private doRemoveTier(groupId: number): void {
        const pin = this.getPin();
        if (!pin) {
            return;
        }
        const headers = this.getAuthHeaders();
        // Dropping a county from a bundle is an edit; dropping a regular plan
        // or ending the subscription changes what plan the listener is on.
        const removed = (this.accountInfo?.memberships || []).find((m: any) => m.groupId === groupId);
        this.http.post<any>('/api/subscription/groups/remove', { groupId }, {
            headers,
            params: { pin: encodeURIComponent(pin) },
        }).subscribe({
            next: (res: any) => {
                this.snackBar.open(res?.canceled ? 'Subscription canceled' : 'Tier removed', 'Close', { duration: 3000 });
                this.refreshAfterPlanChange(!!res?.canceled || !removed?.bundleId);
            },
            error: (error) => {
                this.snackBar.open(serverErrorText(error) || 'Failed to remove tier', 'Close', { duration: 5000 });
            },
        });
    }
    
    /**
     * Refreshes account info after a subscription change. When the listener
     * moved to a different plan (a regular plan added or dropped, All Access
     * switched, or the subscription ended) the app also reloads so the scanner
     * reconnects with the new features and PIN state. Adding or removing
     * counties within a bundle only refreshes in place; the server already
     * pushes the new channel access to the live session. The short delay lets
     * the confirmation snackbar be seen first.
     */
    refreshAfterPlanChange(planChanged: boolean): void {
        this.loadAccountInfo();
        if (planChanged) {
            setTimeout(() => window.location.reload(), 1500);
        }
    }

    onCheckoutSuccess(event: any): void {
        console.log('Checkout successful:', event);
        this.showCheckout = false;
        this.showChangeSubscription = false;
        this.checkoutItems = null;
        // Reload account info to get updated subscription status
        this.loadAccountInfo();
        // Reload page to get updated subscription status
        window.location.reload();
    }

    onCheckoutError(event: any): void {
        console.error('Checkout error:', event);
        // Keep checkout open on error
    }

    onCheckoutCancel(): void {
        this.showCheckout = false;
        this.showChangeSubscription = false;
        this.checkoutItems = null;
    }
    
    getSubscriptionStatusDisplay(): string {
        if (!this.accountInfo) {
            return 'N/A';
        }
        
        const status = this.accountInfo.subscriptionStatusDisplay || this.accountInfo.subscriptionStatus;
        
        // Map status codes to user-friendly messages
        switch (status) {
            case 'not_billed':
                return 'This account is not billed';
            case 'group_admin_managed':
                return 'Billing is managed by your group admin';
            case 'active':
                return 'Active';
            case 'trialing':
                return 'Trialing';
            case 'canceled':
                return 'Canceled';
            case 'past_due':
                return 'Past Due';
            case 'unpaid':
                return 'Unpaid';
            case 'incomplete':
                return 'Incomplete';
            case 'incomplete_expired':
                return 'Incomplete - Expired';
            default:
                return status || 'N/A';
        }
    }
    
    isGroupAdminManaged(): boolean {
        if (!this.accountInfo) {
            return false;
        }
        const status = this.accountInfo.subscriptionStatusDisplay || this.accountInfo.subscriptionStatus;
        return status === 'group_admin_managed' || 
               (this.accountInfo.billingRequired && !this.accountInfo.isGroupAdmin && 
                this.accountInfo.subscriptionStatus === 'group_admin_managed');
    }

    passwordMatchValidator(form: FormGroup): { [key: string]: boolean } | null {
        const newPassword = form.get('newPassword');
        const confirmPassword = form.get('confirmPassword');
        
        if (!newPassword || !confirmPassword) {
            return null;
        }
        
        return newPassword.value === confirmPassword.value ? null : { passwordMismatch: true };
    }
}

