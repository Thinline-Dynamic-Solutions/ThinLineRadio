/*
 * *****************************************************************************
 * Copyright (C) 2019-2024 Chrystian Huot <chrystian@huot.qc.ca>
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

import { ChangeDetectionStrategy, ChangeDetectorRef, Component, Input, OnDestroy, OnInit, ViewChild, ViewEncapsulation } from '@angular/core';
import { FormArray, FormControl, FormGroup } from '@angular/forms';
import { MatSnackBar } from '@angular/material/snack-bar';
import { AdminEvent, RdioScannerAdminService, Config, Group, Tag } from '../admin.service';
import { RdioScannerAdminUsersComponent } from './users/users.component';
import { RdioScannerAdminUserGroupsComponent } from './user-groups/user-groups.component';
import { RdioScannerAdminOptionsComponent } from './options/options.component';
import { RdioScannerAdminLogsComponent } from '../logs/logs.component';
import { RdioScannerAdminToolsComponent } from '../tools/tools.component';
import { Subscription } from 'rxjs';

@Component({
    changeDetection: ChangeDetectionStrategy.OnPush,
    encapsulation: ViewEncapsulation.None,
    selector: 'rdio-scanner-admin-config',
    styleUrls: ['./config.component.scss'],
    templateUrl: './config.component.html',
    standalone: false
})
export class RdioScannerAdminConfigComponent implements OnDestroy, OnInit {
    /** When true the sidebar save/reset buttons are hidden (header bar owns them). */
    @Input() hideActions = false;

    docker = false;

    /** Currently active section in the sidebar nav */
    activeSection = 'user-groups';

    /** Sub-tab on the combined Groups & Tags page */
    groupsTagsTab: 'groups' | 'tags' = 'groups';

    form: FormGroup | undefined;

    /** True while the initial config is being fetched / form being built */
    loading = true;

    /** Store original config for lazy loading */
    originalConfig: Config = {};

    /** Track which systems have had their talkgroups loaded */
    private systemsWithLoadedTalkgroups = new Set<number>();

    // ─── Systems sidebar nav state ────────────────────────────────────────────
    /** Whether the systems sub-nav is expanded in the sidebar */
    systemsNavExpanded = false;

    /** The FormGroup of the currently selected system (for detail view) */
    activeSystemForm: FormGroup | null = null;

    /** Sorted list of system FormGroups for the sidebar */
    get systemsList(): FormGroup[] {
        return (this.systems.controls as FormGroup[])
            .slice()
            .sort((a, b) => (a.value.order || 0) - (b.value.order || 0));
    }

    /**
     * Stable snapshots for child inputs. FormArray.value returns a new array every
     * read — passing that straight into [groups]/[tags] remounts mat-select options
     * on each CD cycle and can wipe talkgroup groupIds/tagId (issue #248).
     */
    groupsValue: Group[] = [];
    tagsValue: Tag[] = [];
    apikeysValue: any[] = [];

    private refreshSelectOptionCaches(): void {
        this.groupsValue = this.groups?.getRawValue() || [];
        this.tagsValue = this.tags?.getRawValue() || [];
        this.apikeysValue = this.apikeys?.getRawValue() || [];
    }

    private isImportedForReview = false;

    /** Preserved from the imported config file — not part of the Angular form. */
    private importedUserAlertPreferences: any[] | null = null;
    private importedDeviceTokens: any[] | null = null;

    /**
     * Timestamp of the last reset() call. Used to suppress the WebSocket
     * config push that arrives right after the HTTP GET already built the form
     * — both carry identical data, rebuilding twice is wasted work.
     */
    private _lastResetTime = 0;

    // Track subscriptions to prevent memory leaks and duplicate subscriptions
    private groupsSubscription?: Subscription;
    private tagsSubscription?: Subscription;
    private statusSubscription?: Subscription;

    get apikeys(): FormArray {
        return (this.form?.get('apikeys') as FormArray) || new FormArray([]);
    }

    get dirwatch(): FormArray {
        return (this.form?.get('dirwatch') as FormArray) || new FormArray([]);
    }

    get downstreams(): FormArray {
        return (this.form?.get('downstreams') as FormArray) || new FormArray([]);
    }

    get groups(): FormArray {
        return (this.form?.get('groups') as FormArray) || new FormArray([]);
    }

    get options(): FormGroup {
        return (this.form?.get('options') as FormGroup) || new FormGroup({});
    }

    get limited(): boolean {
        return this.adminService.limited;
    }

    /** Sidebar sections a role holder may open; every other section is system admin only. */
    private static readonly SECTION_PERMISSIONS: Record<string, string[]> = {
        'user-groups': ['groups.view'],
        'users': ['users.view'],
        'groups-tags': ['tags.edit'],
        'systems': ['systems.view'],
        'system-detail': ['systems.view'],
        'logs': ['logs.view'],
        'listeners': ['listeners.view'],
        'share-links': ['shareLinks.manage'],
        'dispatch-alerts': ['dispatch.send'],
        'system-health': ['health.view'],
        'sdr-health': ['health.view'],
        'call-natures': ['content.callNatures'],
    };

    sectionAllowed(section: string): boolean {
        if (!this.limited) {
            return section !== 'call-natures';
        }
        const perms = RdioScannerAdminConfigComponent.SECTION_PERMISSIONS[section];
        return !!perms?.some(p => this.adminService.can(p));
    }

    can(permission: string): boolean {
        return this.adminService.can(permission);
    }

    private ensureAllowedSection(): void {
        if (this.sectionAllowed(this.activeSection)) {
            return;
        }
        const first = Object.keys(RdioScannerAdminConfigComponent.SECTION_PERMISSIONS)
            .find(s => s !== 'system-detail' && this.sectionAllowed(s));
        if (first) {
            this.activeSection = first;
            this.ngChangeDetectorRef.markForCheck();
        }
    }

    get isCentrallyManaged(): boolean {
        const v = this.options?.get('centralManagementEnabled')?.value;
        return v === true || v === 'true' || v === 1;
    }

    get systems(): FormArray {
        return (this.form?.get('systems') as FormArray) || new FormArray([]);
    }

    get tags(): FormArray {
        return (this.form?.get('tags') as FormArray) || new FormArray([]);
    }

    get users(): FormArray {
        return (this.form?.get('users') as FormArray) || new FormArray([]);
    }

    get userGroups(): FormArray {
        return (this.form?.get('userGroups') as FormArray) || new FormArray([]);
    }

    get keywordLists(): FormArray {
        return (this.form?.get('keywordLists') as FormArray) || new FormArray([]);
    }

    private set config(val: Config | undefined) {
        if (val) {
            this.originalConfig = val;
        }
    }

    private get config(): Config | undefined {
        return this.originalConfig;
    }

    private eventSubscription;

    @ViewChild(RdioScannerAdminUsersComponent) private usersComponent: RdioScannerAdminUsersComponent | undefined;
    @ViewChild(RdioScannerAdminUserGroupsComponent) private userGroupsComponent: RdioScannerAdminUserGroupsComponent | undefined;
    @ViewChild(RdioScannerAdminOptionsComponent) private optionsComponent: RdioScannerAdminOptionsComponent | undefined;
    @ViewChild('logsComponent') private logsComponent: RdioScannerAdminLogsComponent | undefined;
    @ViewChild(RdioScannerAdminToolsComponent) private toolsComponent: RdioScannerAdminToolsComponent | undefined;

    /** Navigate to a specific options panel (called by the global search bar). */
    navigateToOption(panelName: string): void {
        this.setSection('options');
        // Defer so the options component is rendered before we try to open the panel
        setTimeout(() => this.optionsComponent?.openPanel(panelName), 80);
    }

    /** True while a single-system API save is in flight (drives the Save button state). */
    savingSystem = false;

    /** Brief flash on the Save System button after a successful save. */
    systemSaveSuccess = false;
    private systemSaveSuccessTimeout?: ReturnType<typeof setTimeout>;

    constructor(
        private adminService: RdioScannerAdminService,
        private ngChangeDetectorRef: ChangeDetectorRef,
        private matSnackBar: MatSnackBar,
    ) {
        this.eventSubscription = this.adminService.event.subscribe(async (event: AdminEvent) => {
            if ('authenticated' in event && event.authenticated === true) {
                this.config = await this.adminService.getConfig();

                this.reset();
            }

            if ('config' in event) {
                this.config = event.config;

                if (!this.form) {
                    // HTTP response hasn't arrived yet — WS beat it, build now.
                    this.reset();
                } else if (this.form.pristine) {
                    // Only rebuild from a WS push if enough time has passed since
                    // the last reset. If the WS push arrives within 5 s of the
                    // HTTP-triggered build it carries the same data — skip it.
                    const msSinceLastReset = Date.now() - this._lastResetTime;
                    if (msSinceLastReset > 5000) {
                        this.reset();
                    }
                }
            }

            if ('docker' in event) {
                this.docker = event.docker ?? false;
            }

            if ('session' in event) {
                this.ensureAllowedSection();
                this.ngChangeDetectorRef.markForCheck();
            }
        });
    }

    ngOnDestroy(): void {
        this.eventSubscription.unsubscribe();
        this.groupsSubscription?.unsubscribe();
        this.tagsSubscription?.unsubscribe();
        this.statusSubscription?.unsubscribe();
        if (this.systemSaveSuccessTimeout) {
            clearTimeout(this.systemSaveSuccessTimeout);
        }
    }

    async ngOnInit(): Promise<void> {
        if (!this.adminService.authenticated) {
            this.loading = false;
            return;
        }

        this.loading = true;
        this.ngChangeDetectorRef.markForCheck(); // show spinner immediately

        if (this.limited && !this.adminService.session) {
            await this.adminService.loadSession();
        }
        this.ensureAllowedSection();
        // Coming back from Connect with Facebook (/admin?social=…).
        if (new URLSearchParams(window.location.search).has('social') && this.sectionAllowed('social-posting')) {
            this.activeSection = 'social-posting';
        }

        this.config = await this.adminService.getConfig();

        // Yield one animation frame so the browser can paint the loading
        // spinner before we synchronously build the entire form tree.
        await new Promise<void>(resolve => setTimeout(resolve, 0));

        // If the WebSocket already built the form while we were awaiting
        // the HTTP response, don't rebuild it.
        if (!this.form) {
            this.reset();
        }

        this.loading = false;
        this.ngChangeDetectorRef.markForCheck();
    }

    // ─── Section navigation ───────────────────────────────────────────────────

    private static readonly SECTION_LABELS: Record<string, { label: string; icon: string }> = {
        'user-groups': { label: 'User Groups', icon: 'group_work' },
        'subscription-bundles': { label: 'Subscription Bundles', icon: 'inventory_2' },
        'users': { label: 'Users', icon: 'people' },
        'admin-roles': { label: 'Admin Roles', icon: 'admin_panel_settings' },
        'apikeys': { label: 'API Keys', icon: 'vpn_key' },
        'dirwatch': { label: 'Dirwatch', icon: 'folder' },
        'downstreams': { label: 'Downstreams', icon: 'share' },
        'groups-tags': { label: 'Groups & Tags', icon: 'workspaces' },
        'options': { label: 'Options and Settings', icon: 'tune' },
        'systems': { label: 'Systems', icon: 'podcasts' },
        'logs': { label: 'Logs', icon: 'article' },
        'listeners': { label: 'Listeners', icon: 'headset' },
        'share-links': { label: 'Share Links', icon: 'link' },
        'thinline911': { label: 'ThinLine 911', icon: 'local_fire_department' },
        'social-posting': { label: 'Social Posting', icon: 'campaign' },
        'call-natures': { label: 'Call Natures', icon: 'category' },
        'system-health': { label: 'System Health', icon: 'health_and_safety' },
        'dispatch-alerts': { label: 'Dispatch Alerts', icon: 'notification_important' },
        'server-alerts': { label: 'Server Alerts', icon: 'campaign' },
        'sdr-health': { label: 'SDR Health', icon: 'podcasts' },
        'tools': { label: 'Tools', icon: 'build' },
        'assistant': { label: 'Assistant', icon: 'smart_toy' },
        'central-management': { label: 'Central Management', icon: 'hub' },
    };

    /** Phone layout: the sidebar becomes a slide-out menu. */
    mobileNavOpen = false;

    get activeSectionLabel(): string {
        if (this.activeSection === 'system-detail') {
            const sys = this.activeSystemForm?.value;
            return sys?.label?.trim() || (sys?.systemRef ? `Sys ${sys.systemRef}` : 'New System');
        }
        return RdioScannerAdminConfigComponent.SECTION_LABELS[this.activeSection]?.label ?? 'Menu';
    }

    get activeSectionIcon(): string {
        if (this.activeSection === 'system-detail') {
            return 'radio';
        }
        return RdioScannerAdminConfigComponent.SECTION_LABELS[this.activeSection]?.icon ?? 'menu';
    }

    toggleMobileNav(): void {
        this.mobileNavOpen = !this.mobileNavOpen;
        if (this.mobileNavOpen && (this.activeSection === 'systems' || this.activeSection === 'system-detail')) {
            this.systemsNavExpanded = true;
        }
        this.ngChangeDetectorRef.markForCheck();
    }

    closeMobileNav(): void {
        if (!this.mobileNavOpen) {
            return;
        }
        this.mobileNavOpen = false;
        this.ngChangeDetectorRef.markForCheck();
    }

    /** After picking a destination from the phone menu, close it and start at the top. */
    private finishMobileNav(): void {
        if (!this.mobileNavOpen) {
            return;
        }
        this.mobileNavOpen = false;
        window.scrollTo({ top: 0 });
    }

    setSection(section: string): void {
        this.finishMobileNav();
        if (!this.sectionAllowed(section === 'groups' || section === 'tags' ? 'groups-tags' : section === 'keyword-lists' ? 'options' : section)) {
            return;
        }
        // When navigating away from Systems, close the sub-nav and clear selection
        if (section !== 'systems' && section !== 'system-detail') {
            this.systemsNavExpanded = false;
            this.activeSystemForm = null;
        }
        // Legacy Groups / Tags nav ids → combined page
        if (section === 'groups' || section === 'tags') {
            this.groupsTagsTab = section;
            section = 'groups-tags';
        }
        // Legacy Keyword Lists sidebar → Options sub-tab
        let openKeywordLists = false;
        if (section === 'keyword-lists') {
            openKeywordLists = true;
            section = 'options';
        }
        // Central Management section only exists while paired
        if (section === 'central-management' && !this.isCentrallyManaged) {
            section = 'system-health';
        }
        this.activeSection = section;
        this.mobileNavOpen = false;
        this.ngChangeDetectorRef.markForCheck();
        if (openKeywordLists) {
            setTimeout(() => this.optionsComponent?.setActivePanel('keywordLists'));
        }
        if (section === 'logs') {
            setTimeout(() => this.logsComponent?.reload());
        }
    }

    onLeftCentralManagement(): void {
        if (this.activeSection === 'central-management') {
            this.setSection('system-health');
        }
        this.ngChangeDetectorRef.markForCheck();
    }

    setGroupsTagsTab(tab: 'groups' | 'tags'): void {
        this.groupsTagsTab = tab;
        this.ngChangeDetectorRef.markForCheck();
    }

    /** Open Tools and select a specific tool chip (search / deep-link). */
    selectTool(toolId: string): void {
        if (!this.sectionAllowed('tools')) {
            return;
        }
        this.finishMobileNav();
        this.activeSection = 'tools';
        this.systemsNavExpanded = false;
        this.activeSystemForm = null;
        this.mobileNavOpen = false;
        this.ngChangeDetectorRef.markForCheck();
        setTimeout(() => this.toolsComponent?.setSection(toolId));
    }

    onConfigFromTools(config: Config & { __isImport?: boolean }): void {
        const isImport = config.__isImport === true;
        const { __isImport, ...cleanConfig } = config;
        this.reset(cleanConfig, { dirty: true, isImport });
        this.setSection('systems');
    }

    onConfigSavedFromTools(config: Config): void {
        this.reset(config, { dirty: false, isImport: false });
        // Unit and talkgroup imports already saved. Stay on the tool so a second
        // list can be imported without the system menu taking over.
        const tool = this.toolsComponent?.activeSection;
        if (this.activeSection === 'tools' && (tool === 'import-units' || tool === 'import-talkgroups')) {
            this.ngChangeDetectorRef.markForCheck();
            return;
        }
        this.setSection('systems');
    }

    /** Open the systems list (reorder/search). Does not jump into the first system. */
    toggleSystemsSection(): void {
        if (this.activeSection === 'systems') {
            this.systemsNavExpanded = !this.systemsNavExpanded;
        } else {
            this.systemsNavExpanded = true;
            this.activeSystemForm = null;
            this.activeSection = 'systems';
        }
        this.ngChangeDetectorRef.markForCheck();
    }

    /** Navigate to a specific system's detail view */
    selectSystem(systemForm: FormGroup): void {
        this.finishMobileNav();
        this.systemsNavExpanded = true;
        this.activeSystemForm = systemForm;
        this.activeSection = 'system-detail';
        this.mobileNavOpen = false;
        this.ngChangeDetectorRef.markForCheck();
    }

    /** Add a new system and immediately navigate to its detail view */
    addNewSystem(): void {
        const system = this.adminService.newSystemForm();
        system.markAsDirty({ onlySelf: false });
        const maxOrder = this.systemsList.reduce((max, s) => Math.max(max, Number(s.value.order) || 0), 0);
        system.get('order')?.setValue(maxOrder + 1);
        this.systems.push(system);
        this.mobileNavOpen = false;
        this.form?.markAsDirty();
        this.finishMobileNav();
        this.systemsNavExpanded = true;
        this.activeSystemForm = system;
        this.activeSection = 'system-detail';
        this.ngChangeDetectorRef.markForCheck();
    }

    /**
     * Save ONLY the currently open system via the dedicated API endpoint.
     * No page reload — the server merges this one system (preserving other systems'
     * lazily-loaded talkgroups) and broadcasts the new config to live clients.
     */
    async saveCurrentSystem(): Promise<void> {
        if (!this.activeSystemForm) return;

        if (this.activeSystemForm.invalid) {
            this.activeSystemForm.markAllAsTouched();
            this.matSnackBar.open('Fix the highlighted fields before saving.', 'Close', { duration: 4000 });
            return;
        }

        const raw = this.activeSystemForm.getRawValue();
        const system = this.convertSystemForSave(raw);

        this.savingSystem = true;
        let saved = await this.adminService.saveSystem(system);
        if (saved?.removeTalkgroups) {
            if (confirm(`${saved.error}\n\nRemove them?`)) {
                saved = await this.adminService.saveSystem({ ...system, confirmRemoveTalkgroups: saved.removeTalkgroups });
            } else {
                saved = { systems: [], accessWarnings: [], error: 'Not saved. No talkgroups were removed.' };
            }
        }
        this.savingSystem = false;

        if (saved?.error) {
            this.matSnackBar.open(saved.error, 'Close', { duration: 15000 });
        } else if (saved) {
            this.activeSystemForm.markAsPristine();
            this.applySavedSystems(saved.systems, raw);
            // Suppress the EmitConfig echo (arrives within ~5 s) so the open system
            // view isn't torn down and rebuilt right after our own save.
            this._lastResetTime = Date.now();
            this.showSystemSaveSuccess();
            if (saved.pendingTalkgroupRemovals) {
                const n = saved.pendingTalkgroupRemovals;
                this.matSnackBar.open(
                    `${n} talkgroup${n === 1 ? '' : 's'} with calls will disappear once their calls are deleted. That runs in the background; scanning keeps working.`,
                    'Close', { duration: 15000 });
            }
            if (saved.accessWarnings.length) {
                this.showSystemAccessWarnings(saved.accessWarnings);
            }
        } else {
            this.matSnackBar.open('Failed to save system. Please try again.', 'Close', { duration: 4000 });
        }
        this.ngChangeDetectorRef.markForCheck();
    }

    /** The server changed systems (Radio Reference updates); reload and reopen the same system. */
    async reloadAndOpenSystem(systemId: number): Promise<void> {
        const config = await this.adminService.getConfig();
        if (!config) {
            return;
        }
        this.config = config;
        this.reset();
        const form = this.systemsList.find((s) => s.value.id === systemId);
        if (form) {
            this.selectSystem(form);
        }
    }

    private showSystemAccessWarnings(warnings: string[]): void {
        const shown = warnings.slice(0, 3).join('; ');
        const more = warnings.length > 3 ? ` (+${warnings.length - 3} more)` : '';
        this.matSnackBar.open(
            `Listeners won't see all of this system. ${shown}${more}. Grant access in User Groups or turn on Auto-enable new systems / talkgroups.`,
            'Close',
            { duration: 12000 },
        );
    }

    private showSystemSaveSuccess(): void {
        const label = this.activeSystemForm?.get('label')?.value?.trim() || 'System';
        this.matSnackBar.open(`${label} saved`, 'Close', { duration: 1500 });
        this.systemSaveSuccess = true;
        if (this.systemSaveSuccessTimeout) {
            clearTimeout(this.systemSaveSuccessTimeout);
        }
        this.systemSaveSuccessTimeout = setTimeout(() => {
            this.systemSaveSuccess = false;
            this.ngChangeDetectorRef.markForCheck();
        }, 2500);
    }

    /**
     * After a single-system save, reconcile local state with the server response:
     * propagate a server-assigned id into the form (new systems) and refresh the
     * originalConfig entry so lazy-load + getSystemData stay correct without a reload.
     */
    private applySavedSystems(systems: any[], savedRaw: any): void {
        let saved = savedRaw.id ? systems.find(s => s.id === savedRaw.id) : undefined;
        if (!saved && savedRaw.systemRef != null) {
            saved = systems.find(s => s.systemRef === savedRaw.systemRef);
        }
        if (!saved) return;

        if (!savedRaw.id && saved.id) {
            this.activeSystemForm?.get('id')?.setValue(saved.id, { emitEvent: false });
        }

        if (!this.originalConfig.systems) this.originalConfig.systems = [];
        const idx = this.originalConfig.systems.findIndex(s => s.id === saved.id);
        if (idx !== -1) {
            this.originalConfig.systems[idx] = saved;
        } else {
            this.originalConfig.systems.push(saved);
        }

        // A new system's form holds all its talkgroups. An existing one may still
        // be loading them, and marking it loaded would make the next save send a
        // partial list that deletes the rest.
        if (saved.id && !savedRaw.id) this.systemsWithLoadedTalkgroups.add(saved.id);
    }

    /**
     * Apply the flat-form → nested tone-set conversion (and units/talkgroup
     * restoration) for a single system. Shared by the whole-config save and the
     * per-system API save.
     */
    private convertSystemForSave(system: any): any {
        // Units are managed as raw objects (not FormGroups) — always restore
        // from originalConfig which is mutated in-place by the system component
        if (system.id) {
            const originalSystem = this.originalConfig.systems?.find(s => s.id === system.id);
            if (originalSystem) {
                system.units = originalSystem.units || [];
            }
        }

        // Restore talkgroups from original config if they weren't loaded
        if (system.id && !this.systemsWithLoadedTalkgroups.has(system.id)) {
            const originalSystem = this.originalConfig.systems?.find(s => s.id === system.id);
            if (originalSystem?.talkgroups) {
                system.talkgroups = originalSystem.talkgroups;
                return system;
            }
        }

        if (system.talkgroups) {
            system.talkgroups = system.talkgroups.map((talkgroup: any) => {
                if (talkgroup.toneSets && Array.isArray(talkgroup.toneSets)) {
                    talkgroup.toneSets = talkgroup.toneSets.map((toneSet: any) => {
                        const converted: any = {
                            id: toneSet.id,
                            label: toneSet.label,
                            tolerance: toneSet.tolerance || 10,
                        };

                        if (toneSet.aToneFrequency || toneSet.aToneMinDuration) {
                            converted.aTone = {
                                frequency: toneSet.aToneFrequency,
                                minDuration: toneSet.aToneMinDuration || 0,
                            };
                            if (toneSet.aToneMaxDuration) {
                                converted.aTone.maxDuration = toneSet.aToneMaxDuration;
                            }
                        }

                        if (toneSet.bToneFrequency || toneSet.bToneMinDuration) {
                            converted.bTone = {
                                frequency: toneSet.bToneFrequency,
                                minDuration: toneSet.bToneMinDuration || 0,
                            };
                            if (toneSet.bToneMaxDuration) {
                                converted.bTone.maxDuration = toneSet.bToneMaxDuration;
                            }
                        }

                        if (toneSet.longToneFrequency || toneSet.longToneMinDuration) {
                            converted.longTone = {
                                frequency: toneSet.longToneFrequency,
                                minDuration: toneSet.longToneMinDuration || 0,
                            };
                            if (toneSet.longToneMaxDuration) {
                                converted.longTone.maxDuration = toneSet.longToneMaxDuration;
                            }
                        }

                        // Preserve ThinLine 911 downstream fields
                        converted.downstreamEnabled = toneSet.downstreamEnabled || false;
                        if (toneSet.keywordsText && String(toneSet.keywordsText).trim()) {
                            const kws = String(toneSet.keywordsText).split(',').map((k: string) => k.trim()).filter((k: string) => k.length > 0);
                            if (kws.length > 0) {
                                converted.keywords = kws;
                            }
                        }
                        if (toneSet.keywordFallbackAll) {
                            converted.keywordFallbackAll = true;
                        }
                        if (toneSet.downstreamURL) {
                            converted.downstreamURL = toneSet.downstreamURL;
                        }
                        if (toneSet.downstreamAPIKey) {
                            converted.downstreamAPIKey = toneSet.downstreamAPIKey;
                        }

                        if (toneSet.geoCity) {
                            converted.geoCity = toneSet.geoCity;
                        }
                        if (toneSet.geoLat != null && toneSet.geoLat !== '') {
                            converted.geoLat = toneSet.geoLat;
                        }
                        if (toneSet.geoLon != null && toneSet.geoLon !== '') {
                            converted.geoLon = toneSet.geoLon;
                        }
                        if (toneSet.geoRadiusMiles != null && toneSet.geoRadiusMiles !== '') {
                            converted.geoRadiusMiles = toneSet.geoRadiusMiles;
                        }
                        if (toneSet.locationContext) {
                            converted.locationContext = toneSet.locationContext;
                        }
                        if (toneSet.t911State) {
                            converted.t911Location = {
                                state: toneSet.t911State,
                                county: toneSet.t911County || '',
                                city: String(toneSet.t911City || '').trim(),
                            };
                        }

                        const spec = (freq: any, min: any, max: any) => {
                            if (!freq) {
                                return undefined;
                            }
                            const s: any = { frequency: freq, minDuration: min || 0 };
                            if (max) {
                                s.maxDuration = max;
                            }
                            return s;
                        };
                        const patterns = (Array.isArray(toneSet.patterns) ? toneSet.patterns : [])
                            .map((p: any) => p?.kind === 'alert'
                                ? {
                                    alertTone: p.alertFrequency && (p.alertKind !== 'warble' || p.alertFrequency2) ? {
                                        kind: p.alertKind === 'warble' ? 'warble' : 'beeps',
                                        frequency: p.alertFrequency,
                                        ...(p.alertKind === 'warble' ? { frequency2: p.alertFrequency2 } : {}),
                                        ...(p.alertMinCount ? { minCount: p.alertMinCount } : {}),
                                    } : undefined,
                                }
                                : p?.kind === 'long'
                                ? { longTone: spec(p.longToneFrequency, p.longToneMinDuration, p.longToneMaxDuration) }
                                : {
                                    aTone: spec(p?.aToneFrequency, p?.aToneMinDuration, p?.aToneMaxDuration),
                                    bTone: spec(p?.bToneFrequency, p?.bToneMinDuration, p?.bToneMaxDuration),
                                })
                            .filter((p: any) => p.aTone || p.bTone || p.longTone || p.alertTone);
                        if (patterns.length) {
                            converted.patterns = patterns;
                        }

                        return converted;
                    });
                }
                return talkgroup;
            });
        }
        return system;
    }

    /** Remove the currently selected system and return to the overview */
    async removeCurrentSystem(): Promise<void> {
        if (!this.activeSystemForm) return;

        const id = this.activeSystemForm.get('id')?.value;
        const idx = this.systems.controls.indexOf(this.activeSystemForm);

        // Persisted systems are deleted via the API; brand-new (unsaved) systems
        // only need to be dropped from the form.
        if (id) {
            const systems = await this.adminService.deleteSystem(id);
            if (!systems) {
                return; // error already surfaced by the service
            }
            if (this.originalConfig.systems) {
                this.originalConfig.systems = this.originalConfig.systems.filter(s => s.id !== id);
            }
            this.systemsWithLoadedTalkgroups.delete(id);
            // Suppress the EmitConfig echo rebuild.
            this._lastResetTime = Date.now();
            this.matSnackBar.open('System deleted', 'Close', { duration: 1500 });
        }

        if (idx !== -1) {
            this.systems.removeAt(idx);
        }
        if (this.systemsList.length > 0) {
            this.selectSystem(this.systemsList[Math.min(idx, this.systemsList.length - 1)]);
            return;
        }
        this.activeSystemForm = null;
        this.activeSection = 'systems';
        this.ngChangeDetectorRef.markForCheck();
    }

    /** Get the original system data for lazy loading */
    getSystemData(systemForm: FormGroup): any {
        if (!this.originalConfig.systems) return null;
        const systemId = systemForm.value.id;
        if (systemId) {
            return this.originalConfig.systems.find(s => s.id === systemId);
        }
        return null;
    }

    /** Mark that a system has loaded its talkgroups */
    markSystemTalkgroupsLoaded(systemForm: FormGroup): void {
        const systemId = systemForm.value.id;
        if (systemId) {
            this.systemsWithLoadedTalkgroups.add(systemId);
        }
    }

    /** Check if a system has loaded its talkgroups */
    hasSystemLoadedTalkgroups(systemForm: FormGroup): boolean {
        const systemId = systemForm.value.id;
        return systemId ? this.systemsWithLoadedTalkgroups.has(systemId) : false;
    }

    /** Merge units/talkgroups from an emitted config into originalConfig for save. */
    private syncLazyLoadedSystemData(config?: Config): void {
        if (!config?.systems?.length || !this.originalConfig.systems?.length) {
            return;
        }

        config.systems.forEach((importedSystem) => {
            if (!importedSystem.id) {
                return;
            }

            const originalSystem = this.originalConfig.systems!.find((s) => s.id === importedSystem.id);
            if (!originalSystem) {
                return;
            }

            if (importedSystem.units) {
                originalSystem.units = importedSystem.units;
            }

            if (importedSystem.talkgroups) {
                originalSystem.talkgroups = importedSystem.talkgroups;
            }
        });

        if (config.groups) {
            this.originalConfig.groups = config.groups;
        }

        if (config.tags) {
            this.originalConfig.tags = config.tags;
        }
    }

    // ─── Form lifecycle ───────────────────────────────────────────────────────

    reset(config = this.config, options?: { dirty?: boolean, isImport?: boolean }): void {
        // Stamp time so the WebSocket event handler can detect a recent rebuild
        // and skip the redundant second reset.
        this._lastResetTime = Date.now();

        // Tools > Import Units/Talkgroups emit a separate config copy; units and
        // talkgroups are lazy-loaded outside the form and restored from
        // originalConfig on save — merge imported data before rebuilding the form.
        this.syncLazyLoadedSystemData(config);

        // Unsubscribe from previous subscriptions to prevent duplicates
        this.groupsSubscription?.unsubscribe();
        this.tagsSubscription?.unsubscribe();
        this.statusSubscription?.unsubscribe();

        // Clear systems nav state since form is being rebuilt
        this.activeSystemForm = null;
        this.activeSection = this.activeSection === 'system-detail' ? 'systems' : this.activeSection;

        // Clear tracking of loaded talkgroups
        this.systemsWithLoadedTalkgroups.clear();

        this.form = this.adminService.newConfigForm(config);

        // Users, user groups and keyword lists are managed by their own
        // API-backed components — these FormArrays are only a shadow copy of the
        // imported config and are never edited through the config form. Imported
        // data can contain invalid values (e.g. a user with a missing/blank
        // email) that would silently mark the whole form invalid and disable the
        // Save button with no visible error anywhere in the sidebar. Disabling
        // them excludes them from form validity while getRawValue() still returns
        // their values for the full-import save path.
        this.form.get('users')?.disable({ emitEvent: false });
        this.form.get('userGroups')?.disable({ emitEvent: false });
        this.form.get('keywordLists')?.disable({ emitEvent: false });

        // Track if this reset is from an "Import for Review"
        this.isImportedForReview = options?.isImport === true;

        // Preserve imported data that lives outside the Angular form group
        if (options?.isImport) {
            this.importedUserAlertPreferences = Array.isArray((config as any)?.userAlertPreferences)
                ? (config as any).userAlertPreferences
                : null;
            this.importedDeviceTokens = Array.isArray((config as any)?.deviceTokens)
                ? (config as any).deviceTokens
                : null;
        } else {
            this.importedUserAlertPreferences = null;
            this.importedDeviceTokens = null;
        }

        this.statusSubscription = this.form.statusChanges.subscribe(() => {
            this.ngChangeDetectorRef.markForCheck();
        });

        this.refreshSelectOptionCaches();

        this.groupsSubscription = this.groups.valueChanges.subscribe(() => {
            this.refreshSelectOptionCaches();
            this.systems.controls.forEach((system) => {
                const talkgroups = system.get('talkgroups') as FormArray;

                talkgroups.controls.forEach((talkgroup) => {
                    const groupIds = talkgroup.get('groupIds') as FormControl;

                    groupIds?.updateValueAndValidity({ onlySelf: true });

                    if (groupIds?.errors) {
                        groupIds.markAsDirty({ onlySelf: true });
                    }
                });
            });
            this.ngChangeDetectorRef.markForCheck();
        });

        this.tagsSubscription = this.tags.valueChanges.subscribe(() => {
            this.refreshSelectOptionCaches();
            this.systems.controls.forEach((system) => {
                const talkgroups = system.get('talkgroups') as FormArray;

                talkgroups.controls.forEach((talkgroup) => {
                    const tagId = talkgroup.get('tagId') as FormControl;

                    tagId.updateValueAndValidity({ onlySelf: true });

                    if (tagId.errors) {
                        tagId.markAsDirty({ onlySelf: true });
                    }
                });
            });
            this.ngChangeDetectorRef.markForCheck();
        });

        if (options?.dirty === true) {
            this.form.markAsDirty();
        }

        this.ngChangeDetectorRef.markForCheck();

        // Reload users and user groups components if they exist
        setTimeout(() => {
            if (this.usersComponent) {
                this.usersComponent.loadUsers();
            }
            if (this.userGroupsComponent) {
                this.userGroupsComponent.loadGroups();
            }
        }, 0);
        
        // Force revalidation of all talkgroup tagIds after form is fully initialized
        setTimeout(() => {
            this.systems.controls.forEach((system) => {
                const talkgroups = system.get('talkgroups') as FormArray;
                talkgroups.controls.forEach((talkgroup) => {
                    const tagId = talkgroup.get('tagId') as FormControl;
                    if (tagId && tagId.value) {
                        tagId.updateValueAndValidity({ emitEvent: false });
                    }
                });
            });
        }, 100);
    }

}
