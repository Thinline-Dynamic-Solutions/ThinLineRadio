/*
 * *****************************************************************************
 * Copyright (C) 2019-2024 Chrystian Huot <chrystian@huot.qc.ca>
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

import { ChangeDetectionStrategy, ChangeDetectorRef, Component, ElementRef, EventEmitter, Input, NgZone, OnDestroy, OnInit, Output, ViewChild } from '@angular/core';
import { AbstractControl, FormArray, FormBuilder, FormGroup, Validators } from '@angular/forms';
import { MatSelectChange } from '@angular/material/select';
import { MatSnackBar } from '@angular/material/snack-bar';
import { finalize } from 'rxjs/operators';
import { Subscription } from 'rxjs';
import { RdioScannerAdminService, Group, Tag, ToneHistoryAnalyzeResponse, ToneHistoryPartialPattern, ToneHistorySuggestion, ToneSetRecentCall } from '../../../admin.service';
import { RdioScannerToneSet } from '../../../../rdio-scanner';

@Component({
    selector: 'rdio-scanner-admin-talkgroup',
    templateUrl: './talkgroup.component.html',
    styleUrls: ['./talkgroup.component.scss'],
    changeDetection: ChangeDetectionStrategy.OnPush,
    standalone: false
})
export class RdioScannerAdminTalkgroupComponent implements OnInit, OnDestroy {
    @Input() form: FormGroup | undefined;
    @Input() groups: Group[] = [];
    @Input() tags: Tag[] = [];

    /** Loose id match so number/string option values don't deselect (issue #248). */
    compareSelectIds = (a: unknown, b: unknown): boolean => a == b;

    private preservedGroupIds: number[] | null = null;
    private preservedTagId: number | null = null;

    @Output() blacklist = new EventEmitter<void>();

    @Output() remove = new EventEmitter<void>();

    @ViewChild('twoToneFileInput') twoToneFileInput?: ElementRef<HTMLInputElement>;
    @ViewChild('csvFileInput') csvFileInput?: ElementRef<HTMLInputElement>;

    importingToneSets = false;
    syncingToneSets   = false;
    syncToneSetsStatus = '';
    syncSelectedIds   = new Set<string>();

    // Tone sets are collapsed by default to keep the talkgroup editor compact;
    // tracked by tone-set id so the expanded state survives add/remove reorders.
    expandedToneSets = new Set<string>();

    /** A/B vs long-tone exclusivity subscriptions, keyed by tone-set FormGroup. */
    private toneExclusiveSubs = new Map<FormGroup, Subscription>();
    private forwardingSub?: Subscription;
    static readonly defaultToneForwardURL = 'https://thinline911.com/api/tone-alert';

    private readonly abToneKeys = [
        'aToneFrequency', 'aToneMinDuration', 'aToneMaxDuration',
        'bToneFrequency', 'bToneMinDuration', 'bToneMaxDuration',
    ] as const;

    private readonly longToneKeys = [
        'longToneFrequency', 'longToneMinDuration', 'longToneMaxDuration',
    ] as const;

    analyzingToneHistory = false;
    toneHistoryStatus = '';
    toneHistoryError = false;
    toneHistoryComplete = false;
    toneHistorySuggestions: ToneHistorySuggestion[] = [];
    toneHistoryPartialPatterns: ToneHistoryPartialPattern[] = [];
    toneHistoryCallsRequired = 3;
    toneHistoryStats: Pick<ToneHistoryAnalyzeResponse, 'callsScanned' | 'callsWithTones' | 'callsWithCandidates' | 'discoverErrors' | 'patternsBelowThreshold' | 'lookbackHours'> | null = null;

    toneSetRecentCalls: Record<string, ToneSetRecentCall[]> = {};
    toneSetRecentLoading: Record<string, boolean> = {};
    toneSetRecentOpen: Record<string, boolean> = {};

    get apikeys(): any[] {
        return this.form?.root.get('apikeys')?.value as any[] || [];
    }

    get systemId(): number | undefined {
        const systemForm = this.form?.parent?.parent;
        const id = systemForm?.get('id')?.value;
        return typeof id === 'number' && id > 0 ? id : undefined;
    }

    get incidentMappingGeoIncomplete(): boolean {
        const g = this.form?.get('incidentMapping');
        if (!g || g.get('inherit')?.value || !g.get('enabled')?.value) {
            return false;
        }
        const city = String(g.get('geoCity')?.value || '').trim();
        const lat = Number(g.get('geoLat')?.value);
        const lon = Number(g.get('geoLon')?.value);
        const radius = Number(g.get('geoRadiusMiles')?.value);
        return !city || !Number.isFinite(lat) || lat === 0 || !Number.isFinite(lon) || lon === 0 ||
            !Number.isFinite(radius) || radius <= 0;
    }

    // Playback of the dispatch audio behind a learned tone pattern, so the
    // operator can hear the tone-out and name the tone set correctly.
    playingToneCallId: number | null = null;
    private toneAudioElement: HTMLAudioElement | null = null;
    // Object URL backing the current playback; revoked whenever playback stops.
    private toneAudioUrl: string | null = null;
    // Monotonic token: a newer play (or stop) invalidates any in-flight fetch.
    private toneAudioReq = 0;

    constructor(
        private adminService: RdioScannerAdminService,
        private cdr: ChangeDetectorRef,
        private formBuilder: FormBuilder,
        private snackBar: MatSnackBar,
        private ngZone: NgZone,
    ) {
    }

    ngOnInit(): void {
        // Snapshot before mat-select mounts; restore if options remount clears them.
        const groupIds = this.form?.get('groupIds')?.value;
        this.preservedGroupIds = Array.isArray(groupIds) ? [...groupIds] : null;
        const tagId = this.form?.get('tagId')?.value;
        this.preservedTagId = typeof tagId === 'number' ? tagId : null;

        setTimeout(() => this.restoreSelectValuesIfCleared());
        this.wireAllToneSetExclusivity();
        this.forwardingSub = this.form?.get('toneDownstreamEnabled')?.valueChanges.subscribe((on) => {
            const url = this.form?.get('toneDownstreamURL');
            if (on && url && !String(url.value || '').trim()) {
                url.setValue(RdioScannerAdminTalkgroupComponent.defaultToneForwardURL);
                url.markAsDirty();
            }
        });
    }

    ngOnDestroy(): void {
        this.stopToneAudio();
        this.clearToneExclusiveSubs();
        this.forwardingSub?.unsubscribe();
    }

    private restoreSelectValuesIfCleared(): void {
        if (!this.form) {
            return;
        }
        const groupCtrl = this.form.get('groupIds');
        if (groupCtrl && this.preservedGroupIds?.length) {
            const current = groupCtrl.value;
            if (!Array.isArray(current) || current.length === 0) {
                groupCtrl.setValue([...this.preservedGroupIds], { emitEvent: false });
                groupCtrl.updateValueAndValidity({ emitEvent: false });
            }
        }
        const tagCtrl = this.form.get('tagId');
        if (tagCtrl && this.preservedTagId != null && (tagCtrl.value == null || tagCtrl.value === '')) {
            tagCtrl.setValue(this.preservedTagId, { emitEvent: false });
            tagCtrl.updateValueAndValidity({ emitEvent: false });
        }
        this.cdr.markForCheck();
    }

    /**
     * Play (or stop, if already playing) the dispatch audio for one of the calls
     * behind a learned tone pattern. Fetches with the admin token and plays via a
     * blob URL, mirroring the system-health call playback.
     */
    async playToneSampleAudio(callId: number | undefined): Promise<void> {
        if (!callId) {
            return;
        }
        if (this.playingToneCallId === callId) {
            this.ngZone.run(() => {
                this.stopToneAudio();
                this.cdr.markForCheck();
            });
            return;
        }
        this.stopToneAudio();
        const reqId = ++this.toneAudioReq;
        try {
            const response = await fetch(this.adminService.getCallAudioUrl(callId), {
                headers: this.adminService.getFetchHeaders(),
            });
            if (reqId !== this.toneAudioReq) {
                return; // superseded by a newer play/stop
            }
            if (!response.ok) {
                throw new Error(`audio request failed (${response.status})`);
            }
            const blobUrl = URL.createObjectURL(await response.blob());
            if (reqId !== this.toneAudioReq) {
                URL.revokeObjectURL(blobUrl);
                return;
            }
            const audio = new Audio(blobUrl);
            // The fetch/decode continuation may resume outside Angular's zone, so
            // run the state mutations inside it to guarantee the OnPush view (the
            // play/stop icon) refreshes deterministically.
            const finish = () => {
                // Only the current playback tears down; a superseded one was
                // already stopped (and its URL revoked) by stopToneAudio().
                if (this.toneAudioElement === audio) {
                    this.ngZone.run(() => {
                        this.stopToneAudio();
                        this.cdr.markForCheck();
                    });
                }
            };
            audio.onended = finish;
            audio.onerror = () => {
                finish();
                this.snackBar.open('Failed to play call audio', '', { duration: 4000 });
            };
            this.ngZone.run(() => {
                this.toneAudioElement = audio;
                this.toneAudioUrl = blobUrl;
                this.playingToneCallId = callId;
                this.cdr.markForCheck();
            });
            await audio.play();
        } catch {
            if (reqId === this.toneAudioReq) {
                this.ngZone.run(() => {
                    this.stopToneAudio();
                    this.snackBar.open('Failed to play call audio', '', { duration: 4000 });
                    this.cdr.markForCheck();
                });
            }
        }
    }

    isToneSamplePlaying(callId: number | undefined): boolean {
        return !!callId && this.playingToneCallId === callId;
    }

    private stopToneAudio(): void {
        // Bump the token so any in-flight fetch aborts when it resolves.
        this.toneAudioReq++;
        if (this.toneAudioElement) {
            this.toneAudioElement.onended = null;
            this.toneAudioElement.onerror = null;
            this.toneAudioElement.pause();
            this.toneAudioElement = null;
        }
        if (this.toneAudioUrl) {
            URL.revokeObjectURL(this.toneAudioUrl);
            this.toneAudioUrl = null;
        }
        this.playingToneCallId = null;
    }

    getToneSets(): FormArray {
        if (!this.form) {
            return this.formBuilder.array([]) as FormArray;
        }
        let toneSetsArray = this.form.get('toneSets') as FormArray;
        if (!toneSetsArray) {
            toneSetsArray = this.formBuilder.array([]);
            this.form.addControl('toneSets', toneSetsArray);
        }
        return toneSetsArray;
    }

    addToneSet(toneSet?: Partial<RdioScannerToneSet>, expand = false): void {
        const id = toneSet?.id || this.generateToneSetId();
        const toneSetForm = this.formBuilder.group({
            id: [id],
            label: [toneSet?.label || '', Validators.required],
            aToneFrequency: [toneSet?.aTone?.frequency ?? null],
            aToneMinDuration: [toneSet?.aTone?.minDuration ?? null],
            aToneMaxDuration: [toneSet?.aTone?.maxDuration ?? null],
            bToneFrequency: [toneSet?.bTone?.frequency ?? null],
            bToneMinDuration: [toneSet?.bTone?.minDuration ?? null],
            bToneMaxDuration: [toneSet?.bTone?.maxDuration ?? null],
            longToneFrequency: [toneSet?.longTone?.frequency ?? null],
            longToneMinDuration: [toneSet?.longTone?.minDuration ?? null],
            longToneMaxDuration: [toneSet?.longTone?.maxDuration ?? null],
            tolerance: [toneSet?.tolerance ?? 10],
            // ThinLine 911 downstream forwarding (per tone set)
            downstreamEnabled: [(toneSet as any)?.downstreamEnabled ?? false],
            keywordsText: [Array.isArray((toneSet as any)?.keywords) ? (toneSet as any).keywords.join(', ') : ''],
            keywordFallbackAll: [(toneSet as any)?.keywordFallbackAll ?? false],
            downstreamURL: [(toneSet as any)?.downstreamURL ?? ''],
            downstreamAPIKey: [(toneSet as any)?.downstreamAPIKey ?? ''],
            geoCity: [toneSet?.geoCity ?? ''],
            geoLat: [toneSet?.geoLat ?? null],
            geoLon: [toneSet?.geoLon ?? null],
            geoRadiusMiles: [toneSet?.geoRadiusMiles ?? null],
            locationContext: [toneSet?.locationContext ?? ''],
            patterns: this.formBuilder.array(
                ((toneSet as any)?.patterns || []).map((p: any) => this.adminService.newTonePatternForm(p)),
            ),
        });
        this.getToneSets().push(toneSetForm);
        this.wireToneSetExclusivity(toneSetForm);
        if (expand) {
            this.expandedToneSets.add(id);
        }
    }

    tonePatterns(toneSet: AbstractControl): FormArray {
        return toneSet.get('patterns') as FormArray;
    }

    addTonePattern(toneSet: AbstractControl): void {
        let patterns = toneSet.get('patterns') as FormArray | null;
        if (!patterns) {
            patterns = this.formBuilder.array([]);
            (toneSet as FormGroup).addControl('patterns', patterns);
        }
        patterns.push(this.adminService.newTonePatternForm());
        toneSet.markAsDirty();
    }

    removeTonePattern(toneSet: AbstractControl, index: number): void {
        this.tonePatterns(toneSet).removeAt(index);
        toneSet.markAsDirty();
    }

    removeToneSet(index: number): void {
        const ctrl = this.getToneSets().at(index);
        const label = (ctrl?.get('label')?.value || '').toString().trim() || `tone set ${index + 1}`;
        if (!confirm(`Are you sure you want to delete ${label}?`)) {
            return;
        }
        const id = ctrl?.get('id')?.value;
        if (id) {
            this.expandedToneSets.delete(id);
        }
        if (ctrl instanceof FormGroup) {
            this.unwireToneSetExclusivity(ctrl);
        }
        this.getToneSets().removeAt(index);
    }

    /** True when any A/B tone field has a value — long-tone inputs should be locked. */
    isLongToneLocked(ctrl: AbstractControl): boolean {
        return this.hasAbToneInput(ctrl);
    }

    /** True when any long-tone field has a value — A/B inputs should be locked. */
    isAbToneLocked(ctrl: AbstractControl): boolean {
        return this.hasLongToneInput(ctrl);
    }

    private wireAllToneSetExclusivity(): void {
        for (const ctrl of this.getToneSets().controls) {
            if (ctrl instanceof FormGroup) {
                this.wireToneSetExclusivity(ctrl);
            }
        }
    }

    private wireToneSetExclusivity(toneSet: FormGroup): void {
        this.unwireToneSetExclusivity(toneSet);
        this.syncToneModeExclusivity(toneSet);
        const sub = toneSet.valueChanges.subscribe(() => {
            this.syncToneModeExclusivity(toneSet);
        });
        this.toneExclusiveSubs.set(toneSet, sub);
    }

    private unwireToneSetExclusivity(toneSet: FormGroup): void {
        const sub = this.toneExclusiveSubs.get(toneSet);
        if (sub) {
            sub.unsubscribe();
            this.toneExclusiveSubs.delete(toneSet);
        }
    }

    private clearToneExclusiveSubs(): void {
        for (const sub of this.toneExclusiveSubs.values()) {
            sub.unsubscribe();
        }
        this.toneExclusiveSubs.clear();
    }

    private isToneFieldFilled(value: unknown): boolean {
        return value !== null && value !== undefined && value !== '';
    }

    private hasAbToneInput(ctrl: AbstractControl): boolean {
        return this.abToneKeys.some((key) => this.isToneFieldFilled(ctrl.get(key)?.value));
    }

    private hasLongToneInput(ctrl: AbstractControl): boolean {
        return this.longToneKeys.some((key) => this.isToneFieldFilled(ctrl.get(key)?.value));
    }

    private syncToneModeExclusivity(toneSet: FormGroup): void {
        const hasAb = this.hasAbToneInput(toneSet);
        const hasLong = this.hasLongToneInput(toneSet);

        if (hasAb) {
            this.clearToneFields(toneSet, this.longToneKeys);
            this.setToneFieldsEnabled(toneSet, this.longToneKeys, false);
            this.setToneFieldsEnabled(toneSet, this.abToneKeys, true);
        } else if (hasLong) {
            this.clearToneFields(toneSet, this.abToneKeys);
            this.setToneFieldsEnabled(toneSet, this.abToneKeys, false);
            this.setToneFieldsEnabled(toneSet, this.longToneKeys, true);
        } else {
            this.setToneFieldsEnabled(toneSet, this.abToneKeys, true);
            this.setToneFieldsEnabled(toneSet, this.longToneKeys, true);
        }
        this.cdr.markForCheck();
    }

    private clearToneFields(toneSet: FormGroup, keys: readonly string[]): void {
        for (const key of keys) {
            const ctrl = toneSet.get(key);
            if (ctrl && this.isToneFieldFilled(ctrl.value)) {
                ctrl.setValue(null, { emitEvent: false });
            }
        }
    }

    private setToneFieldsEnabled(toneSet: FormGroup, keys: readonly string[], enabled: boolean): void {
        for (const key of keys) {
            const ctrl = toneSet.get(key);
            if (!ctrl) {
                continue;
            }
            if (enabled && ctrl.disabled) {
                ctrl.enable({ emitEvent: false });
            } else if (!enabled && ctrl.enabled) {
                ctrl.disable({ emitEvent: false });
            }
        }
    }

    isToneSetExpanded(ctrl: AbstractControl): boolean {
        return this.expandedToneSets.has(ctrl.get('id')?.value);
    }

    toggleToneSet(ctrl: AbstractControl): void {
        const id = ctrl.get('id')?.value;
        if (!id) {
            return;
        }
        if (this.expandedToneSets.has(id)) {
            this.expandedToneSets.delete(id);
        } else {
            this.expandedToneSets.add(id);
        }
    }

    toneSetTitle(ctrl: AbstractControl, index: number): string {
        const label = (ctrl.get('label')?.value || '').toString().trim();
        const base = label || `Tone set ${index + 1}`;
        const loc = this.toneSetLocationSummary(ctrl);
        return loc ? `${base} · ${loc}` : base;
    }

    toneSetLocationSummary(ctrl: AbstractControl): string {
        const city = (ctrl.get('geoCity')?.value || '').toString().trim();
        if (city) {
            const radius = ctrl.get('geoRadiusMiles')?.value;
            return radius ? `${city} (${radius} mi)` : city;
        }
        const lat = ctrl.get('geoLat')?.value;
        const lon = ctrl.get('geoLon')?.value;
        if (typeof lat === 'number' && typeof lon === 'number' && lat !== 0 && lon !== 0) {
            return `${lat.toFixed(4)}, ${lon.toFixed(4)}`;
        }
        return '';
    }

    toneSetHasLocation(ctrl: AbstractControl): boolean {
        return !!this.toneSetLocationSummary(ctrl);
    }

    triggerToneImport(format: ToneImportFormat): void {
        if (format === 'twotone') {
            this.twoToneFileInput?.nativeElement.click();
        } else {
            this.csvFileInput?.nativeElement.click();
        }
    }

    async handleToneImport(event: Event, format: ToneImportFormat): Promise<void> {
        const input = event.target as HTMLInputElement;
        const file = input?.files?.[0];
        if (!file || !this.form) {
            return;
        }

        let content = '';
        try {
            content = await file.text();
        } catch {
            this.snackBar.open('Unable to read the selected file', '', { duration: 4000 });
            input.value = '';
            return;
        }

        this.importingToneSets = true;
        this.adminService.importToneSets(format, content)
            .pipe(finalize(() => {
                this.importingToneSets = false;
                if (input) {
                    input.value = '';
                }
            }))
            .subscribe({
                next: (response) => {
                    const imported = response?.toneSets || [];
                    if (imported.length > 0) {
                        this.appendImportedToneSets(imported);
                        const label = format === 'twotone' ? 'TwoToneDetect' : 'CSV';
                        this.snackBar.open(`Imported ${imported.length} tone set${imported.length === 1 ? '' : 's'} from ${label}`, '', { duration: 4000 });
                    } else {
                        this.snackBar.open('No tone sets were found in the selected file', '', { duration: 5000 });
                    }

                    if (response?.warnings?.length) {
                        this.snackBar.open(response.warnings.join(' '), 'Dismiss', { duration: 6000 });
                    }
                },
                error: (error) => {
                    const message = error?.error?.error || 'Failed to import tone sets';
                    this.snackBar.open(message, '', { duration: 6000 });
                },
            });
    }

    allToneSetsForwardingEnabled(): boolean {
        const controls = this.getToneSets().controls;
        return controls.length > 0 && controls.every(c => c.get('downstreamEnabled')?.value === true);
    }

    setAllToneSetsForwarding(enabled: boolean): void {
        this.getToneSets().controls.forEach(ctrl => {
            ctrl.get('downstreamEnabled')?.setValue(enabled);
        });
    }

    isToneSetSelected(id: string): boolean {
        return this.syncSelectedIds.has(id);
    }

    toggleToneSetSelection(id: string, checked: boolean): void {
        if (checked) {
            this.syncSelectedIds.add(id);
        } else {
            this.syncSelectedIds.delete(id);
        }
    }

    selectAllToneSets(): void {
        const all = this.getToneSets().controls.every(c => this.syncSelectedIds.has(c.get('id')?.value));
        if (all) {
            // All already selected — deselect all (toggle behaviour)
            this.syncSelectedIds.clear();
        } else {
            this.getToneSets().controls.forEach(c => {
                const id = c.get('id')?.value;
                if (id) this.syncSelectedIds.add(id);
            });
        }
    }

    syncToneSetsToDownstream(url: string, apiKey: string): void {
        if (!url || this.syncingToneSets) return;

        const toneSets = this.getToneSets().controls
            .filter(c => this.syncSelectedIds.has(c.get('id')?.value))
            .map(c => ({
                id:    c.get('id')?.value    || '',
                label: c.get('label')?.value || '',
            }))
            .filter(ts => ts.label);

        if (toneSets.length === 0) {
            this.snackBar.open('No tone sets selected to sync', '', { duration: 3000 });
            return;
        }

        this.syncingToneSets    = true;
        this.syncToneSetsStatus = '';

        this.adminService.syncToneSets(url, apiKey, toneSets)
            .pipe(finalize(() => { this.syncingToneSets = false; }))
            .subscribe({
                next: () => {
                    this.syncToneSetsStatus = `✓ Synced ${toneSets.length} tone set${toneSets.length === 1 ? '' : 's'}`;
                    this.snackBar.open('Tone sets synced to ThinLine 911', '', { duration: 4000 });
                },
                error: (err) => {
                    const msg = err?.error?.error || 'Sync failed — check URL and API key';
                    this.syncToneSetsStatus = `✗ ${msg}`;
                    this.snackBar.open(msg, '', { duration: 5000 });
                },
            });
    }

    analyzeToneHistory(): void {
        if (!this.form || this.analyzingToneHistory) {
            return;
        }

        const talkgroupId = this.form.get('id')?.value;
        const systemId = this.systemId;
        if (!talkgroupId || !systemId) {
            this.snackBar.open('Save this talkgroup first so it has a database ID', '', { duration: 5000 });
            return;
        }

        this.stopToneAudio();
        this.analyzingToneHistory = true;
        this.toneHistoryComplete = false;
        this.toneHistoryError = false;
        this.toneHistoryStatus = '';
        this.toneHistorySuggestions = [];
        this.toneHistoryPartialPatterns = [];
        this.toneHistoryStats = null;
        this.cdr.markForCheck();

        this.adminService.analyzeToneHistory(systemId, talkgroupId)
            .pipe(finalize(() => {
                this.analyzingToneHistory = false;
                this.cdr.markForCheck();
            }))
            .subscribe({
                next: (response) => {
                    this.toneHistoryComplete = true;
                    this.toneHistoryError = false;
                    this.toneHistoryCallsRequired = response?.callsRequired ?? 3;
                    this.toneHistorySuggestions = response?.suggestions || [];
                    this.toneHistoryPartialPatterns = response?.partialPatterns || [];
                    this.toneHistoryStats = {
                        callsScanned: response?.callsScanned ?? 0,
                        callsWithTones: response?.callsWithTones ?? 0,
                        callsWithCandidates: response?.callsWithCandidates ?? 0,
                        discoverErrors: response?.discoverErrors ?? 0,
                        patternsBelowThreshold: response?.patternsBelowThreshold ?? 0,
                        lookbackHours: response?.lookbackHours ?? 168,
                    };
                    if (this.toneHistorySuggestions.length > 0) {
                        this.toneHistoryStatus = `Found ${this.toneHistorySuggestions.length} pattern${this.toneHistorySuggestions.length === 1 ? '' : 's'} (≥${this.toneHistoryCallsRequired} calls each)`;
                    } else {
                        this.toneHistoryStatus = response?.message || `No patterns with at least ${this.toneHistoryCallsRequired} matching calls`;
                    }
                    this.cdr.markForCheck();
                },
                error: (error) => {
                    this.toneHistoryComplete = true;
                    this.toneHistoryError = true;
                    this.toneHistoryStatus = error?.error?.error || 'Tone history analysis failed';
                    this.cdr.markForCheck();
                },
            });
    }

    addSuggestedToneSet(suggestion: ToneHistorySuggestion): void {
        if (!this.form || !suggestion?.toneSet) {
            return;
        }
        if (!this.form.get('toneDetectionEnabled')?.value) {
            this.form.get('toneDetectionEnabled')?.setValue(true);
        }
        this.addToneSet({
            ...suggestion.toneSet,
            label: suggestion.label || suggestion.toneSet.label,
        }, true);
        // Stop playback if it belonged to the suggestion we just consumed.
        if (this.isSuggestionCallId(suggestion, this.playingToneCallId)) {
            this.stopToneAudio();
        }
        this.toneHistorySuggestions = this.toneHistorySuggestions.filter((s) => s !== suggestion);
        this.cdr.markForCheck();
    }

    addPartialToneSet(partial: ToneHistoryPartialPattern): void {
        if (!this.form || !partial?.toneSet) {
            return;
        }
        if (!this.form.get('toneDetectionEnabled')?.value) {
            this.form.get('toneDetectionEnabled')?.setValue(true);
        }
        this.addToneSet({
            ...partial.toneSet,
            label: partial.label || partial.toneSet.label,
        }, true);
        this.toneHistoryPartialPatterns = this.toneHistoryPartialPatterns.filter((p) => p !== partial);
        this.cdr.markForCheck();
    }

    toneSetIdOf(toneSet: AbstractControl): string {
        return String(toneSet.get('id')?.value || '').trim();
    }

    toggleToneSetRecentCalls(toneSet: AbstractControl, event?: Event): void {
        event?.stopPropagation();
        const id = this.toneSetIdOf(toneSet);
        if (!id) return;
        const nextOpen = !this.toneSetRecentOpen[id];
        this.toneSetRecentOpen[id] = nextOpen;
        if (!nextOpen) {
            this.cdr.markForCheck();
            return;
        }
        const systemId = this.systemId ?? 0;
        const talkgroupId = Number(this.form?.get('id')?.value || 0);
        this.toneSetRecentLoading[id] = true;
        this.cdr.markForCheck();
        this.adminService.getToneSetRecentCalls(systemId, talkgroupId, id, 10)
            .pipe(finalize(() => {
                this.toneSetRecentLoading[id] = false;
                this.cdr.markForCheck();
            }))
            .subscribe({
                next: (res) => {
                    this.toneSetRecentCalls[id] = res?.calls || [];
                    this.cdr.markForCheck();
                },
                error: () => {
                    this.toneSetRecentCalls[id] = [];
                    this.cdr.markForCheck();
                },
            });
    }

    private isSuggestionCallId(suggestion: ToneHistorySuggestion, callId: number | null): boolean {
        if (!callId) {
            return false;
        }
        return (suggestion.callIds || []).includes(callId) ||
            (suggestion.samples || []).some((s) => s.callId === callId);
    }

    private appendImportedToneSets(toneSets: RdioScannerToneSet[]): void {
        if (!this.form) {
            return;
        }

        if (!this.form.get('toneDetectionEnabled')?.value) {
            this.form.get('toneDetectionEnabled')?.setValue(true);
        }

        toneSets.forEach((toneSet) => this.addToneSet(toneSet));
    }

    private generateToneSetId(): string {
        return `tone-set-${Date.now()}-${Math.random().toString(36).substr(2, 9)}`;
    }
}

type ToneImportFormat = 'twotone' | 'csv';
